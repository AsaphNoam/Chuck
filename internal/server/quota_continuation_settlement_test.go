package server

import (
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-01.R80: a refused start can settle only the admitted execution.
// A durable refusal survives restart without earning a notice or a retry.
func TestQuotaRefusedStartSettlementSurvivesRestart(t *testing.T) {
	home := t.TempDir()
	store, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Now().UTC()
	const agentID = "agent"
	if err := store.WriteAgent(state.Agent{AgentID: agentID, Name: agentID, Interface: "chat", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	reset, due := now.Add(-2*time.Minute), now.Add(-time.Minute)
	q, err := store.ObserveQuota(state.QuotaObservation{
		AgentID: agentID, EpisodeID: "episode", SourceGeneration: "source", ExecutingTurn: "original-turn",
		ObservedAt: now.Add(-3 * time.Minute), ResetAt: &reset, DueAt: &due, State: state.QuotaScheduled,
		Owner: state.QuotaOwner{Kind: "ordinary"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ClaimQuota(agentID, q.EpisodeID, q.Revision, "attempt"); err != nil {
		t.Fatal(err)
	}
	claim, err := store.GetQuota(agentID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AdmitQuotaTurn(claim, "current-generation", "current-turn"); err != nil {
		t.Fatal(err)
	}
	admitted, err := store.GetQuota(agentID)
	if err != nil {
		t.Fatal(err)
	}
	settlement := quotaContinuationSettlement{store: store}
	const reason = "provider_start_failed"
	for _, tc := range []struct {
		generation, turn string
	}{
		{"stale-generation", "current-turn"},
		{"current-generation", "stale-turn"},
	} {
		refusal := quotaStartRefusal{agentID, claim.EpisodeID, claim.AttemptToken, tc.generation, tc.turn, reason}
		if held, err := settlement.holdRefusedStart(refusal); err != nil || held {
			t.Fatalf("hold stale refusal: held=%t, err=%v", held, err)
		}
		got, err := store.GetQuota(agentID)
		if err != nil || got.Revision != admitted.Revision || got.State != state.QuotaClaimed {
			t.Fatalf("stale refusal changed admission: %+v, err=%v", got, err)
		}
	}
	refusal := quotaStartRefusal{agentID, claim.EpisodeID, claim.AttemptToken, "current-generation", "current-turn", reason}
	if held, err := settlement.holdRefusedStart(refusal); err != nil || !held {
		t.Fatalf("hold refused start: held=%t, err=%v", held, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if err := reopened.RecoverQuotaClaims(); err != nil {
		t.Fatal(err)
	}
	got, err := reopened.GetQuota(agentID)
	if err != nil || got.State != state.QuotaNeedsAttention || got.ReasonCode != reason ||
		got.EpisodeID != claim.EpisodeID || got.AttemptToken != claim.AttemptToken ||
		got.ContinuedGeneration != "current-generation" || got.ContinuedTurn != "current-turn" ||
		got.Revision != admitted.Revision+1 || got.DueAt != nil || got.NoticeKey != "" || got.SuccessConfirmed {
		t.Fatalf("restart changed refused admission: %+v, err=%v", got, err)
	}
}
