package quota

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/testfixture"
)

// ASRG-5 / TS-10.R47: a full batch of skipped or failing references cannot
// starve a later healthy exact-session cleanup.
func TestQuotaCleanupAdvancesPastBlockedBatch(t *testing.T) {
	store, owner := cleanupFixture(t)
	owner.checks.cleanupTried = make(map[string]quotaCleanupAttempt)
	owner.checks.cleanupSpecs = make(map[string]runtime.QuotaCheckSpec)
	owner.checks.running = make(map[string]bool)
	var last string
	for i := 0; i <= state.MaxQuotaDueBatch; i++ {
		id := fmt.Sprintf("cleanup_%02d", i)
		last = id
		if err := store.WriteAgent(state.Agent{AgentID: id, Name: id, Role: "default", Project: "my-app",
			Backend: "codex", Model: "gpt", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
		q, err := store.ObserveQuota(state.QuotaObservation{AgentID: id, EpisodeID: id, SourceGeneration: "source-generation",
			ExecutingTurn: "source-turn", Owner: state.QuotaOwner{Kind: "ordinary"},
			ObservedAt: time.Now().UTC().Add(-61 * time.Minute), State: state.QuotaUnknownReset, Check: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.ClaimQuota(id, q.EpisodeID, q.Revision, "token"); err != nil {
			t.Fatal(err)
		}
		q, _ = store.GetQuota(id)
		if err := store.StartQuotaCheck(id, q.EpisodeID, q.Revision, q.AttemptToken, "codex-acp"); err != nil {
			t.Fatal(err)
		}
		q, _ = store.GetQuota(id)
		if err := store.RecordQuotaCheckSession(id, q.EpisodeID, q.Revision, q.AttemptToken, id); err != nil {
			t.Fatal(err)
		}
		q, _ = store.GetQuota(id)
		if err := store.FinishQuotaCheck(id, q.EpisodeID, q.Revision, q.AttemptToken, state.QuotaCheckResult{Outcome: state.QuotaCheckFailed}); err != nil {
			t.Fatal(err)
		}
		switch {
		case i < 3:
			owner.checks.running[id] = true
		case i < 6:
			owner.checks.cleanupTried[id+"\x00"+id] = quotaCleanupAttempt{at: time.Now()}
		case i < state.MaxQuotaDueBatch:
			// A provider failing initialization cannot resolve its recorded
			// reference; the later healthy selection still must run.
			owner.checks.cleanupSpecs[id+"\x00"+id] = runtime.QuotaCheckSpec{BackendType: "codex-acp", Env: []string{"HOME=" + t.TempDir(), "FAKEACP_INIT_STDERR=cleanup unavailable"}}
		}
	}
	dir := t.TempDir()
	deleted := filepath.Join(dir, "deleted.json")
	owner.checks.cleanupSpecs[last+"\x00"+last] = runtime.QuotaCheckSpec{BackendType: "codex-acp",
		Env: []string{"HOME=" + dir, "FAKEACP_SCENARIO=stream_text", "FAKEACP_CAPS=1", "FAKEACP_DELETE_LOG=" + deleted}}
	// First sweep visits exactly one bounded batch; second reaches the ninth.
	owner.checks.cleanup(context.Background())
	if q, _ := store.GetQuota(last); q.CheckSession == "" {
		t.Fatal("cleanup exceeded its batch")
	}
	owner.checks.cleanup(context.Background())
	if q, err := store.GetQuota(last); err != nil || q.CheckSession != "" {
		t.Fatalf("healthy cleanup starved: %+v err=%v", q, err)
	}
	if raw, err := os.ReadFile(deleted); err != nil || !strings.Contains(string(raw), `"`+last+`"`) {
		t.Fatalf("exact session not deleted: %s err=%v", raw, err)
	}
	// Exhaustion wraps the cursor; skipped references remain owned and retryable.
	owner.checks.cleanup(context.Background())
	if owner.checks.cleanupCursor != "" {
		t.Fatalf("cursor did not wrap: %q", owner.checks.cleanupCursor)
	}
	if refs, err := store.PendingQuotaCheckCleanups(state.MaxQuotaDueBatch); err != nil || len(refs) != state.MaxQuotaDueBatch {
		t.Fatalf("blocked references lost: %d err=%v", len(refs), err)
	}
}

// ARCH-QUOTA-4 / TS-10.R47: an exact cleanup held by an unresponsive provider
// process does not delay an independent due claim on the shared dispatch loop.
func TestStalledQuotaCleanupDoesNotDelayIndependentClaim(t *testing.T) {
	store, owner := cleanupFixture(t)
	q := seedQuota(t, store, "cleanup")
	if _, err := store.DB().Exec(`UPDATE quota_intents SET state='needs_attention', due_at=NULL, check_session='probe', check_backend='codex-acp' WHERE agent_id=?`, q.AgentID); err != nil {
		t.Fatal(err)
	}
	owner.checks.cleanupSpecs = map[string]runtime.QuotaCheckSpec{q.AgentID + "\x00probe": {BackendType: "codex-acp", Env: []string{"HOME=" + t.TempDir(), "FAKEACP_INIT_HANG=1"}}}
	other := seedQuota(t, store, "independent")
	if _, err := store.DB().Exec(`UPDATE quota_intents SET due_at=?, owner_json='{"kind":"room","room_id":"missing","attempt_id":"source","turn":"discussion"}' WHERE agent_id=?`, time.Now().UTC().Add(-time.Second).Format(time.RFC3339), other.AgentID); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	owner.Dispatch(context.Background())
	if elapsed := time.Since(begin); elapsed > 2*time.Second {
		t.Fatalf("dispatch waited %v on the stalled cleanup", elapsed)
	}
	if fresh, err := store.GetQuota(other.AgentID); err != nil || fresh.State == state.QuotaScheduled {
		t.Fatalf("independent due row did not advance during cleanup: %+v err=%v", fresh, err)
	}
	owner.checks.mu.Lock()
	busy := owner.checks.cleanupBusy
	owner.checks.mu.Unlock()
	if !busy {
		t.Fatal("cleanup did not stay owned while its provider stalled")
	}
	for deadline := time.Now().Add(15 * time.Second); busy && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		owner.checks.mu.Lock()
		busy = owner.checks.cleanupBusy
		owner.checks.mu.Unlock()
	}
	if busy {
		t.Fatal("bounded cleanup never released its sweep")
	}
	if fresh, _ := store.GetQuota(q.AgentID); fresh.CheckSession != "probe" {
		t.Fatalf("failed cleanup lost its exact reference: %+v", fresh)
	}
}

func cleanupFixture(t *testing.T) (*state.Store, *Owner) {
	t.Helper()
	store := quotaTestStore(t)
	registry := runtime.NewRegistry(store)
	var fake testfixture.FakeACP
	t.Cleanup(func() { _ = fake.Close() })
	registry.Chat().SetCommand(fake.Copy(t))
	owner := New(store, t.TempDir(), slog.New(slog.DiscardHandler), time.Second, Effects{
		Generation:   registry.Generation,
		DisposeCheck: registry.CleanupQuotaCheckSession,
		Touch:        func(string) error { return nil },
		LockConfig:   func() func() { return func() {} },
		ReadPolicy:   func() (Policy, error) { return Policy{Enabled: true}, nil },
	})
	return store, owner
}

// Q3 / TS-10.R47: cleanup retries the exact probe with the selection that
// created it, not whatever the catalog says now.
func TestQuotaCleanupUsesCreatingSelection(t *testing.T) {
	store, owner := cleanupFixture(t)
	const id = "exact"
	seedQuota(t, store, id)
	q, err := store.ObserveQuota(state.QuotaObservation{
		AgentID: id, EpisodeID: "checked", SourceGeneration: "source", ExecutingTurn: "source-turn",
		Owner: state.QuotaOwner{Kind: "ordinary"}, ObservedAt: time.Now().Add(-2 * time.Hour),
		State: state.QuotaUnknownReset, Check: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ClaimQuota(id, q.EpisodeID, q.Revision, "token"); err != nil {
		t.Fatal(err)
	}
	q, _ = store.GetQuota(id)
	if err := store.StartQuotaCheck(id, q.EpisodeID, q.Revision, q.AttemptToken, "codex-acp"); err != nil {
		t.Fatal(err)
	}
	q, _ = store.GetQuota(id)
	if err := store.RecordQuotaCheckSession(id, q.EpisodeID, q.Revision, q.AttemptToken, "probe-exact"); err != nil {
		t.Fatal(err)
	}
	q, _ = store.GetQuota(id)
	if err := store.FinishQuotaCheck(id, q.EpisodeID, q.Revision, q.AttemptToken, state.QuotaCheckResult{Outcome: state.QuotaCheckFailed}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	delLog := dir + "/delete.json"
	owner.checks.cleanupSpecs = map[string]runtime.QuotaCheckSpec{id + "\x00probe-exact": {BackendType: "codex-acp",
		Env: []string{"HOME=" + dir, "FAKEACP_SCENARIO=stream_text", "FAKEACP_CAPS=1", "FAKEACP_DELETE_LOG=" + delLog}}}
	owner.checks.cleanup(context.Background())
	if deleted, _ := os.ReadFile(delLog); !strings.Contains(string(deleted), `"probe-exact"`) {
		t.Fatalf("cleanup did not use the creating selection: %s", deleted)
	}
	if q, _ := store.GetQuota(id); q.CheckSession != "" {
		t.Fatalf("cleanup reference unresolved: %+v", q)
	}
}
