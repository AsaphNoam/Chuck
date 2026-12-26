package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-16.R6/R7: workers on two origins may run together, while a second
// capture on a busy origin and captures beyond the host cap stay durable.
func TestFollowUpSchedulingRetainsSaturatedCaptures(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	srv, h, firstOrigin, _ := followUpServer(t, map[string]string{"FAKEACP_FOLLOW_UP_HOLD": release})
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o600) })
	launch := func() string {
		t.Helper()
		code, body := sendJSON(t, h, http.MethodPost, "/api/sessions", map[string]string{"role": "furole", "project": "fuproj"})
		if code != http.StatusCreated {
			t.Fatalf("launch %d: %s", code, body)
		}
		var response sessionResponse
		if err := json.Unmarshal(body, &response); err != nil {
			t.Fatal(err)
		}
		waitStatus(t, srv, response.Agent.AgentID, "idle")
		return response.Agent.AgentID
	}
	secondOrigin, thirdOrigin := launch(), launch()
	capture := func(request, origin string) state.FollowUp {
		t.Helper()
		item, replay, err := srv.CreateFollowUp(followUpCaller{}, followUpCreateInput{
			RequestID: request, OriginAgentID: origin, Input: "Saved " + request,
		})
		if err != nil || replay || item.Generation.State != "pending" {
			t.Fatalf("capture %s: %+v, replay=%v, err=%v", request, item, replay, err)
		}
		return item
	}
	active := func(f state.FollowUp) bool { return f.Generation.State == "running" && f.Generation.Session != "" }
	first := capture("first", firstOrigin)
	waitFollowUp(t, srv, first.ItemID, active)
	same := capture("same origin", firstOrigin)
	assertPending := func(saved state.FollowUp) {
		t.Helper()
		current, err := srv.stateStore.ReadFollowUp(saved.ItemID)
		if err != nil || current.Generation.State != "pending" || current.Generation.Attempt != "" ||
			current.Revision != saved.Revision || current.CaptureInput != saved.CaptureInput {
			t.Fatalf("saturated capture changed: %+v (%v)", current, err)
		}
	}
	srv.dispatchFollowUpGenerations(t.Context())
	assertPending(same)
	second := capture("second origin", secondOrigin)
	waitFollowUp(t, srv, second.ItemID, active)
	third := capture("third origin", thirdOrigin)
	srv.dispatchFollowUpGenerations(t.Context())
	assertPending(same)
	assertPending(third)
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, saved := range []state.FollowUp{first, same, second, third} {
		done := waitFollowUp(t, srv, saved.ItemID, func(f state.FollowUp) bool { return f.Generation.State == "completed" })
		if done.CaptureInput != saved.CaptureInput || done.Revision != saved.Revision+1 {
			t.Fatalf("formulation changed capture identity or input: %+v", done)
		}
	}
}

// TS-16.R7: a failed startup write must not strand an old claim or replay
// its prompt. The worker must still dispatch pending captures after recovery.
func TestFollowUpStartupRetriesInterruptedRecoveryAfterWriteLock(t *testing.T) {
	srv, _, origin, before := followUpServer(t, nil)
	caller := followUpCaller{}
	capture := func(id string) state.FollowUp {
		t.Helper()
		item, _, err := srv.CreateFollowUp(caller, followUpCreateInput{
			RequestID: id, OriginAgentID: origin, Input: id,
		})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	saved := capture("Before restart")
	claimed, ok, err := srv.stateStore.ClaimFollowUpGeneration(saved.ItemID)
	if err != nil || !ok {
		t.Fatalf("claim: %v (%v)", ok, err)
	}
	pending := capture("Still waiting")
	locker, err := state.Open(srv.configStore.Home())
	if err != nil {
		t.Fatal(err)
	}
	defer locker.Close()
	// Each Store has one write connection. Keep the real contention while
	// shortening the worker connection's timeout for this test only.
	if _, err := srv.stateStore.DB().Exec("PRAGMA busy_timeout=10"); err != nil {
		t.Fatal(err)
	}
	if _, err := locker.DB().Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv.startFollowUpWorker(ctx)
	old, err := srv.stateStore.ReadFollowUp(saved.ItemID)
	if err != nil || old.Generation.State != "running" || old.Generation.Attempt != claimed.Generation.Attempt {
		t.Fatalf("startup under write lock: %+v (%v)", old, err)
	}
	if _, err := locker.DB().Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}

	// Poll durable state only. waitFollowUp also drives dispatch, which would
	// bypass the production worker loop that this test exercises.
	deadline := time.Now().Add(10 * time.Second)
	for {
		waiting, err := srv.stateStore.ReadFollowUp(pending.ItemID)
		if err != nil {
			t.Fatal(err)
		}
		if waiting.Generation.State == "completed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending capture did not complete: %+v", waiting)
		}
		time.Sleep(20 * time.Millisecond)
	}
	old, err = srv.stateStore.ReadFollowUp(saved.ItemID)
	if err != nil || old.Generation.State != "interrupted" || old.Generation.Attempt != claimed.Generation.Attempt ||
		old.Revision != saved.Revision || old.CaptureInput != saved.CaptureInput {
		t.Fatalf("interrupted capture after pending work completed: %+v (%v)", old, err)
	}
	if got := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); got != *before+1 {
		t.Fatalf("provider prompts = %d, want %d (one pending formulation)", got, *before+1)
	}
	cancel()
	retried, replay, err := srv.UpdateFollowUp(caller, saved.ItemID, followUpUpdateInput{
		RequestID: "retry after lock", ExpectedRevision: saved.Revision, Retry: true,
	})
	if err != nil || replay || retried.Generation.State != "pending" || retried.ItemID != saved.ItemID {
		t.Fatalf("retry: %+v, replay=%v, err=%v", retried, replay, err)
	}
}

// TS-16.R7: startup interrupts a claimed attempt and leaves pending work
// available. Retrying uses the same item and evidence with a fresh attempt.
func TestFollowUpStartupPreservesCaptureThroughInterruptedRetry(t *testing.T) {
	srv := testServer(t, true)
	if err := srv.stateStore.WriteAgent(state.Agent{AgentID: "a_saved", Name: "Origin", Project: "my-app", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	caller := followUpCaller{}
	input := followUpCreateInput{
		RequestID: "saved", OriginAgentID: "a_saved", Selection: " selected ",
		Instruction: " retain ", Input: " follow up ",
		Sources: []followUpSourceInput{{Kind: "passage", Label: "Pin", Excerpt: "Saved evidence", AgentID: "a_saved", SeqFrom: 1, SeqTo: 1}},
	}
	saved, replay, err := srv.CreateFollowUp(caller, input)
	if err != nil || replay {
		t.Fatalf("capture: %+v, replay=%v, err=%v", saved, replay, err)
	}
	pending, _, err := srv.CreateFollowUp(caller, followUpCreateInput{RequestID: "waiting", OriginAgentID: "a_saved", Input: "Still waiting"})
	if err != nil {
		t.Fatal(err)
	}
	claimed, ok, err := srv.stateStore.ClaimFollowUpGeneration(saved.ItemID)
	if err != nil || !ok {
		t.Fatalf("claim: %v (%v)", ok, err)
	}

	store, err := state.Open(srv.configStore.Home())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	restarted := New(srv.configStore, store, runtime.NewRegistry(store), config.DefaultConfig(), srv.log)
	// Startup recovery is synchronous. Prevent provider dispatch and the
	// unrelated cleanup sweep while inspecting the recovered rows.
	restarted.followUps().cleanupMu.Lock()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	restarted.startFollowUpWorker(ctx)
	interrupted, replay, err := restarted.CreateFollowUp(caller, input)
	if err != nil || !replay || interrupted.ItemID != saved.ItemID || interrupted.Generation.State != "interrupted" ||
		interrupted.Generation.Attempt != claimed.Generation.Attempt || interrupted.Revision != saved.Revision {
		t.Fatalf("recovered capture: %+v, replay=%v, err=%v", interrupted, replay, err)
	}
	waiting, err := store.ReadFollowUp(pending.ItemID)
	if err != nil || waiting.Generation.State != "pending" || waiting.Generation.Attempt != "" {
		t.Fatalf("pending capture after startup: %+v (%v)", waiting, err)
	}
	retry := followUpUpdateInput{RequestID: "retry", ExpectedRevision: saved.Revision, Retry: true}
	retried, replay, err := restarted.UpdateFollowUp(caller, saved.ItemID, retry)
	if err != nil || replay || retried.Generation.State != "pending" || retried.ItemID != saved.ItemID ||
		retried.CaptureSelection != input.Selection || retried.CaptureInstruction != input.Instruction ||
		retried.CaptureInput != input.Input || len(retried.Sources) != 1 || retried.Sources[0].Excerpt != "Saved evidence" ||
		!reflect.DeepEqual(retried.Sources, saved.Sources) {
		t.Fatalf("retry: %+v, replay=%v, err=%v", retried, replay, err)
	}
	fresh, ok, err := store.ClaimFollowUpGeneration(saved.ItemID)
	if err != nil || !ok || fresh.Generation.Attempt == claimed.Generation.Attempt {
		t.Fatalf("fresh attempt: %+v, claimed=%v, err=%v", fresh.Generation, ok, err)
	}
	replayed, replay, err := restarted.UpdateFollowUp(caller, saved.ItemID, retry)
	if err != nil || !replay || replayed.Generation.Attempt != fresh.Generation.Attempt {
		t.Fatalf("retry replay: %+v, replay=%v, err=%v", replayed, replay, err)
	}
	if applied, err := store.FinishFollowUpGeneration(saved.ItemID, claimed.Generation.Attempt, state.FollowUpGenerationResult{
		Title: "Obsolete result", Description: "From before restart",
	}); err != nil || applied {
		t.Fatalf("old attempt published: %v (%v)", applied, err)
	}
}
