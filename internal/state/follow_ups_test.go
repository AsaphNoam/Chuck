package state

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func followUpFixture(t *testing.T) (*Store, string, FollowUpCollection) {
	t.Helper()
	st, home := newTestStore(t)
	c, err := st.EnsureFollowUpCollection("my-app", "tok-1", "My App")
	if err != nil {
		t.Fatal(err)
	}
	return st, home, c
}

func req(c FollowUpCollection, caller, op, id, hash string) FollowUpRequest {
	return FollowUpRequest{Caller: caller, CollectionID: c.CollectionID, Op: op, RequestID: id, PayloadHash: hash}
}

func capture(t *testing.T, st *Store, c FollowUpCollection, id string, generate bool) FollowUp {
	t.Helper()
	f, replay, err := st.CreateFollowUp(req(c, "operator", "create", id, "h-"+id),
		FollowUp{OriginAgentID: "a_1", OriginName: "Atlas", CaptureSelection: "retry policy"},
		[]FollowUpSource{{Label: "Pinned passage", Kind: "passage", Excerpt: "retry policy", AgentID: "a_1", SeqFrom: 4, SeqTo: 4}}, generate)
	if err != nil || replay {
		t.Fatalf("create: %v replay=%v", err, replay)
	}
	return f
}

func TestLegacySidecarRecoveryCanAdvanceAfterUpgrade(t *testing.T) {
	st, home, collection := followUpFixture(t)
	f := capture(t, st, collection, "capture", true)
	f, ok, err := st.ClaimFollowUpGeneration(f.ItemID)
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	c := SidecarCleanup{Attempt: f.Generation.Attempt, BackendType: "antigravity-acp", Session: "allocated", OwnerID: f.ItemID, Allocation: &SidecarAllocation{Route: "native"}}
	if err := st.ReserveFollowUpSidecar(c); err != nil {
		t.Fatal(err)
	}
	const legacy = `{"Route":"native","Binding":"binding","Source":"parent","ModelID":"","Scratch":"one","Child":"","Effort":"","Fast":false,"PID":321,"Birth":"2026-01-01T12:01:02.123456+02:00","Recovery":{"Scratch":"two","PID":322,"Birth":"2026-01-01T12:02:02+02:00"}}`
	if _, err := st.db.Exec("UPDATE sidecar_cleanups SET allocation_json=?", legacy); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rows, err := st.PendingSidecarCleanups()
	if err != nil || len(rows) != 1 {
		t.Fatalf("pending: %v %v", rows, err)
	}
	before := rows[0]
	if err := st.VerifySidecarAllocation(before); err != nil {
		t.Fatal(err)
	}
	next := *before.Allocation
	next.Recovery = nil
	if err := st.UpdateSidecarAllocation(before, next); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateSidecarAllocation(before, next); !errors.Is(err, ErrFollowUpConflict) {
		t.Fatalf("stale update: %v", err)
	}
	before.Allocation = &next
	if err := st.VerifySidecarAllocation(before); err != nil {
		t.Fatal(err)
	}
}

func TestFollowUpSidecarAllocationSurvivesSupersessionAndRestart(t *testing.T) {
	st, home, c := followUpFixture(t)
	f := capture(t, st, c, "capture", true)
	f, ok, err := st.ClaimFollowUpGeneration(f.ItemID)
	if err != nil || !ok {
		t.Fatalf("claim = %t, %v", ok, err)
	}
	a := SidecarCleanup{Attempt: f.Generation.Attempt, OwnerID: f.ItemID, Session: "alloc-native",
		BackendType: "antigravity-acp", Allocation: &SidecarAllocation{Route: "native", Binding: "creating-scope", Source: "parent"}}
	if err := st.ReserveFollowUpSidecar(a); err != nil {
		t.Fatal(err)
	}
	fresh := a
	fresh.Session = "alloc-fresh"
	if err := st.ReserveFollowUpSidecar(fresh); !errors.Is(err, ErrFollowUpConflict) {
		t.Fatalf("unsettled native allowed a second allocation: %v", err)
	}
	if applied, err := st.FinishFollowUpGeneration(f.ItemID, a.Attempt, FollowUpGenerationResult{Title: "too soon"}); applied || !errors.Is(err, ErrFollowUpConflict) {
		t.Fatalf("publication while cleanup owed: %t, %v", applied, err)
	}
	title := "Manual title"
	edited, _, _, err := st.MutateFollowUp(req(c, "operator", "edit", "edit", "edit"), f.ItemID, f.Revision, FollowUpMutation{Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ResolveSidecarAttempt(a.Attempt); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	owed, err := st.PendingSidecarCleanups()
	if err != nil || len(owed) != 1 || owed[0].Session != a.Session || owed[0].Allocation.Child != "" {
		t.Fatalf("after restart = %+v, %v", owed, err)
	}
	retry := req(c, "operator", "retry", "retry", "retry")
	if _, _, _, err := st.MutateFollowUp(retry, f.ItemID, edited.Revision, FollowUpMutation{Retry: true}); !errors.Is(err, ErrFollowUpCleanupOwed) {
		t.Fatalf("retry while cleanup owed: %v", err)
	}
	if err := st.RecordSidecarAllocationChild(a, "child"); err != nil {
		t.Fatal(err)
	}
	if err := st.ResolveSidecarCleanup(a.Attempt, a.Session); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordSidecarAllocationChild(a, "late"); !errors.Is(err, ErrFollowUpConflict) {
		t.Fatalf("late callback recreated cleanup: %v", err)
	}
	retried, _, _, err := st.MutateFollowUp(retry, f.ItemID, edited.Revision, FollowUpMutation{Retry: true})
	if err != nil || retried.Generation.State != "pending" || retried.Title != title {
		t.Fatalf("retry after settlement = %+v, %v", retried, err)
	}
}

// TS-16.R1: a token names exactly one collection; a recreated project with
// the same slug and a new token gets a separate collection, and both remain.
func TestFollowUpCollectionsBindByTokenNotSlug(t *testing.T) {
	st, _, old := followUpFixture(t)
	again, err := st.EnsureFollowUpCollection("my-app", "tok-1", "")
	if err != nil || again.CollectionID != old.CollectionID {
		t.Fatalf("same token = %+v %v", again, err)
	}
	fresh, err := st.EnsureFollowUpCollection("my-app", "tok-2", "My App")
	if err != nil || fresh.CollectionID == old.CollectionID {
		t.Fatalf("recreated project acquired the old collection: %+v %v", fresh, err)
	}
	if _, err := st.EnsureFollowUpCollection("other", "tok-1", ""); !errors.Is(err, ErrFollowUpInvalid) {
		t.Fatalf("token moved to another slug: %v", err)
	}
	all, _ := st.FollowUpCollectionsForSlug("my-app")
	if len(all) != 2 {
		t.Fatalf("collections = %+v", all)
	}
	if got, _ := st.BindFollowUpOrigin("a_1", old.CollectionID); got != old.CollectionID {
		t.Fatalf("bind = %s", got)
	}
	if got, _ := st.BindFollowUpOrigin("a_1", fresh.CollectionID); got != old.CollectionID {
		t.Fatalf("binding moved to %s", got)
	}
}

// TS-16.R5/R6: create commits once per request; a replay returns the same
// item and a changed payload under the same key conflicts. Records survive
// reopening the database.
func TestFollowUpCreateIsIdempotentAndDurable(t *testing.T) {
	st, home, c := followUpFixture(t)
	f := capture(t, st, c, "r1", true)
	if f.Revision != 1 || f.Status != "open" || f.Generation.State != "pending" || len(f.Sources) != 1 || f.CreatedBy != "operator" {
		t.Fatalf("created = %+v", f)
	}
	again, replay, err := st.CreateFollowUp(req(c, "operator", "create", "r1", "h-r1"), FollowUp{OriginAgentID: "a_1"}, nil, true)
	if err != nil || !replay || again.ItemID != f.ItemID {
		t.Fatalf("replay = %+v %v %v", again, replay, err)
	}
	if _, _, err := st.CreateFollowUp(req(c, "operator", "create", "r1", "other"), FollowUp{OriginAgentID: "a_1"}, nil, true); !errors.Is(err, ErrFollowUpRequestConflict) {
		t.Fatalf("changed payload: %v", err)
	}
	if _, _, err := st.CreateFollowUp(req(c, "agent:a_2", "create", "r1", "x"), FollowUp{OriginAgentID: "a_2", Title: "T", Description: "D"}, nil, false); err != nil {
		t.Fatalf("another caller's key: %v", err)
	}
	if list, _ := st.ListFollowUps(FollowUpFilter{CollectionID: c.CollectionID}); len(list) != 2 {
		t.Fatalf("list = %d", len(list))
	}
	st.Close()
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.ReadFollowUp(f.ItemID)
	if err != nil || got.CaptureSelection != "retry policy" || got.Sources[0].SeqFrom != 4 {
		t.Fatalf("after restart = %+v %v", got, err)
	}
}

// TS-16.R5/R8: a stale revision conflicts with the current item; an edit
// supersedes the running formulation, whose late result cannot overwrite it.
func TestFollowUpEditSupersedesFormulation(t *testing.T) {
	st, _, c := followUpFixture(t)
	f := capture(t, st, c, "r1", true)
	claimed, ok, err := st.ClaimFollowUpGeneration(f.ItemID)
	if err != nil || !ok || claimed.Generation.State != "running" || claimed.Generation.ExpectedRevision != 1 {
		t.Fatalf("claim = %+v %v %v", claimed, ok, err)
	}
	if _, ok, _ := st.ClaimFollowUpGeneration(f.ItemID); ok {
		t.Fatal("second worker claimed the same item")
	}
	title := "Operator title"
	edited, _, superseded, err := st.MutateFollowUp(req(c, "operator", "edit", "e1", "he"), f.ItemID, 1, FollowUpMutation{Title: &title})
	if err != nil || edited.Revision != 2 || superseded != claimed.Generation.Attempt || edited.Generation.State != "superseded" {
		t.Fatalf("edit = %+v superseded=%q %v", edited, superseded, err)
	}
	if _, _, _, err := st.MutateFollowUp(req(c, "agent:a_2", "edit", "e2", "he2"), f.ItemID, 1, FollowUpMutation{Title: &title}); !errors.Is(err, ErrFollowUpConflict) {
		t.Fatalf("stale edit: %v", err)
	}
	applied, err := st.FinishFollowUpGeneration(f.ItemID, claimed.Generation.Attempt, FollowUpGenerationResult{Title: "Generated", Description: "D"})
	if err != nil || applied {
		t.Fatalf("late result applied=%v %v", applied, err)
	}
	got, _ := st.ReadFollowUp(f.ItemID)
	if got.Title != "Operator title" || got.Revision != 2 {
		t.Fatalf("after late result = %+v", got)
	}
	// Replay of the accepted edit returns the canonical item, not a conflict.
	if again, replay, _, err := st.MutateFollowUp(req(c, "operator", "edit", "e1", "he"), f.ItemID, 1, FollowUpMutation{Title: &title}); err != nil || !replay || again.Revision != 2 {
		t.Fatalf("edit replay = %+v %v %v", again, replay, err)
	}
}

// TS-16.R8: a current attempt publishes once; resolve during generation
// leaves the item resolved; restart fences running attempts as interrupted
// and retry claims a fresh attempt for the same item.
func TestFollowUpGenerationLifecycle(t *testing.T) {
	st, home, c := followUpFixture(t)
	f := capture(t, st, c, "r1", true)
	claimed, _, _ := st.ClaimFollowUpGeneration(f.ItemID)
	if err := st.RecordFollowUpGenerationSession(f.ItemID, claimed.Generation.Attempt, "sess-1"); err != nil {
		t.Fatal(err)
	}
	if applied, err := st.FinishFollowUpGeneration(f.ItemID, claimed.Generation.Attempt, FollowUpGenerationResult{Title: "T", Description: "D", Route: "native"}); err != nil || !applied {
		t.Fatalf("apply = %v %v", applied, err)
	}
	got, _ := st.ReadFollowUp(f.ItemID)
	if got.Title != "T" || got.Revision != 2 || got.Generation.State != "completed" || got.Generation.Route != "native" {
		t.Fatalf("applied = %+v", got)
	}
	if applied, _ := st.FinishFollowUpGeneration(f.ItemID, claimed.Generation.Attempt, FollowUpGenerationResult{Title: "again"}); applied {
		t.Fatal("result published twice")
	}

	g := capture(t, st, c, "r2", true)
	gc, _, _ := st.ClaimFollowUpGeneration(g.ItemID)
	_ = st.RecordFollowUpGenerationSession(g.ItemID, gc.Generation.Attempt, "sess-2")
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	st = reopened
	sessions, err := st.InterruptFollowUpGenerations()
	if err != nil || sessions[g.ItemID] != "sess-2" {
		t.Fatalf("interrupt = %v %v", sessions, err)
	}
	if applied, _ := st.FinishFollowUpGeneration(g.ItemID, gc.Generation.Attempt, FollowUpGenerationResult{Title: "late"}); applied {
		t.Fatal("interrupted attempt published")
	}
	retried, _, _, err := st.MutateFollowUp(req(c, "operator", "retry", "t1", "ht"), g.ItemID, 1, FollowUpMutation{Retry: true})
	if err != nil || retried.Generation.State != "pending" || retried.Revision != 1 {
		t.Fatalf("retry = %+v %v", retried, err)
	}
	again, ok, _ := st.ClaimFollowUpGeneration(g.ItemID)
	if !ok || again.Generation.Attempt == gc.Generation.Attempt {
		t.Fatalf("retry attempt = %+v", again.Generation)
	}
	if applied, err := st.FinishFollowUpGeneration(g.ItemID, gc.Generation.Attempt, FollowUpGenerationResult{Title: "late"}); err != nil || applied {
		t.Fatalf("old result settled the newer attempt: applied=%v err=%v", applied, err)
	}
	resolved, _, superseded, err := st.MutateFollowUp(req(c, "operator", "resolve", "s1", "hs"), g.ItemID, 1, FollowUpMutation{Status: "resolved"})
	if err != nil || resolved.Status != "resolved" || superseded == "" {
		t.Fatalf("resolve = %+v %q %v", resolved, superseded, err)
	}
	if applied, _ := st.FinishFollowUpGeneration(g.ItemID, again.Generation.Attempt, FollowUpGenerationResult{Title: "late"}); applied {
		t.Fatal("result reopened or overwrote a resolved item")
	}
	if counts, _ := st.FollowUpOpenCounts(c.CollectionID); counts["a_1"] != 1 {
		t.Fatalf("open counts = %v", counts)
	}
}

// TS-16.R5: concurrent editors at the same revision — exactly one wins.
func TestFollowUpConcurrentEditsOneWins(t *testing.T) {
	st, _, c := followUpFixture(t)
	f := capture(t, st, c, "r1", false)
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			title := string(rune('A' + i))
			_, _, _, err := st.MutateFollowUp(req(c, "operator", "edit", "c"+title, "h"+title), f.ItemID, 1, FollowUpMutation{Title: &title})
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrFollowUpConflict):
		default:
			t.Fatalf("unexpected: %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("wins = %d", wins)
	}
}

// ARCH-POST028-17 (TS-16.R4, INV §16): the list's source read is an indexed
// range per item, so appended sources grow neither the entry nor the rows the
// read visits; the item read still returns every source.
func TestFollowUpListSourceReadIsIndexBounded(t *testing.T) {
	st, _, c := followUpFixture(t)
	f := capture(t, st, c, "many", false)
	for round := 0; round < 100; round++ {
		sources := make([]FollowUpSource, 20)
		for i := range sources {
			sources[i] = FollowUpSource{Label: "s", Kind: "passage", Excerpt: "e", AgentID: "a_1", SeqFrom: 1, SeqTo: 1}
		}
		next, _, _, err := st.MutateFollowUp(req(c, "operator", "update", fmt.Sprintf("u%03d", round), "h"), f.ItemID, f.Revision, FollowUpMutation{AddSources: sources})
		if err != nil {
			t.Fatalf("append %d: %v", round, err)
		}
		f = next
	}
	page, err := st.ListFollowUps(FollowUpFilter{CollectionID: c.CollectionID})
	if err != nil || len(page) != 1 || page[0].SourceCount != 2001 || len(page[0].Sources) != FollowUpListSources || page[0].Sources[FollowUpListSources-1].Ordinal != FollowUpListSources-1 {
		t.Fatalf("list = %+v err=%v", page, err)
	}
	rows, err := st.db.Query(`EXPLAIN QUERY PLAN `+followUpListSourcesSQL(1), FollowUpListExcerptRunes, FollowUpListExcerptRunes, f.ItemID, FollowUpListSources)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(detail, "SCAN ") || strings.Contains(detail, "TEMP B-TREE") {
			t.Fatalf("list source read is not an indexed range: %s", detail)
		}
	}
	if full, err := st.ReadFollowUp(f.ItemID); err != nil || len(full.Sources) != 2001 || full.SourceCount != 2001 {
		t.Fatalf("detail = %d sources err=%v", len(full.Sources), err)
	}
}
