package quota

import (
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func quotaTestStore(t *testing.T) *state.Store {
	t.Helper()
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func quotaTestClaim(t *testing.T, due *quotaDueDispatch, id string) state.QuotaIntent {
	t.Helper()
	q, ok := due.claimQuota(seedQuota(t, due.store, id))
	if !ok {
		t.Fatal("claim due quota")
	}
	return q
}

func refuseQuotaWrites(t *testing.T, store *state.Store, table, column, when string) func() {
	t.Helper()
	write := func(sql string) {
		t.Helper()
		if _, err := store.DB().Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	write(fmt.Sprintf("CREATE TRIGGER refuse_writes BEFORE UPDATE OF %s ON %s WHEN %s BEGIN SELECT RAISE(ABORT, 'write refused'); END", column, table, when))
	return func() { write("DROP TRIGGER refuse_writes") }
}

func seedQuota(t *testing.T, store *state.Store, id string) state.QuotaIntent {
	t.Helper()
	if err := store.WriteAgent(state.Agent{AgentID: id, Name: id, Role: "default", Project: "my-app", Backend: "claude", Model: "sonnet", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	observed := now.Add(-2 * time.Minute)
	reset := now.Add(-time.Minute)
	due := now
	q, err := store.ObserveQuota(state.QuotaObservation{AgentID: id, EpisodeID: "episode", SourceGeneration: "generation", ExecutingTurn: "turn", Owner: state.QuotaOwner{Kind: "ordinary"}, ObservedAt: observed, ResetAt: &reset, DueAt: &due, State: state.QuotaScheduled})
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestRefusedUnstartedHoldIsRetried(t *testing.T) {
	store := quotaTestStore(t)
	due := quotaDueDispatch{store: store, log: slog.New(slog.DiscardHandler), touch: func(string) {}}
	q := quotaTestClaim(t, &due, "held")
	restore := refuseQuotaWrites(t, store, "quota_intents", "state", "NEW.state='needs_attention'")
	due.holdUnstarted(q, "owner_unavailable")
	restore()
	due.retryUnstarted(t.Context())
	got, err := store.GetQuota(q.AgentID)
	if err != nil || got.State != state.QuotaNeedsAttention || got.ReasonCode != "owner_unavailable" {
		t.Fatalf("retried hold = %s/%s, %v", got.State, got.ReasonCode, err)
	}
}

func TestRefusedQuotaClaimsAreBounded(t *testing.T) {
	store := quotaTestStore(t)
	due := quotaDueDispatch{store: store, log: slog.New(slog.DiscardHandler), touch: func(string) {}}
	restore := refuseQuotaWrites(t, store, "quota_intents", "state", "NEW.state='deferred'")
	for i := range maxRefusedSettlements {
		q := quotaTestClaim(t, &due, fmt.Sprint("held-", i))
		due.deferUnstarted(q, "busy", 0)
	}
	q := seedQuota(t, store, "next")
	if _, ok := due.claimQuota(q); ok {
		t.Error("claimed past the bound")
	}
	restore()
	due.retryUnstarted(t.Context())
	if _, ok := due.claimQuota(q); !ok {
		t.Error("claims stayed paused after a settlement committed")
	}
}
