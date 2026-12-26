package server

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestQuotaCheckSettlementFencesLateReadyAfterCancel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel bool
		want   string
	}{
		{name: "ready", want: state.QuotaScheduled},
		{name: "cancelled during probe", cancel: true, want: state.QuotaCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const agentID, episode, token, probe = "a_check", "episode", "attempt", "probe"
			store, err := state.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			now := time.Now().UTC()
			if err := store.WriteAgent(state.Agent{AgentID: agentID, Name: "Check", Project: "alpha", Interface: "chat", CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			q, err := store.ObserveQuota(state.QuotaObservation{
				AgentID: agentID, EpisodeID: episode, SourceGeneration: "generation", ExecutingTurn: "turn",
				Owner: state.QuotaOwner{Kind: "ordinary"}, ObservedAt: now.Add(-2 * time.Hour),
				State: state.QuotaUnknownReset, Check: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := store.ClaimQuota(agentID, episode, q.Revision, token); err != nil {
				t.Fatal(err)
			}
			read := func() state.QuotaIntent {
				t.Helper()
				q, err := store.GetQuota(agentID)
				if err != nil {
					t.Fatal(err)
				}
				return q
			}
			if err := store.StartQuotaCheck(agentID, episode, read().Revision, token, "codex-acp"); err != nil {
				t.Fatal(err)
			}
			spec := runtime.QuotaCheckSpec{BackendType: "codex-acp", ModelID: "checked-model"}
			checks := quotaCheckSettlement{
				store: store,
				log:   slog.New(slog.DiscardHandler),
				disposeSession: func(context.Context, runtime.QuotaCheckSpec, string) error {
					t.Fatal("cleanup swept a probe still owned by its check")
					return nil
				},
			}
			checks.runCheck = func(ctx context.Context, launched runtime.QuotaCheckSpec) runtime.QuotaCheckOutcome {
				if err := launched.OnSessionCreated(probe); err != nil {
					t.Fatal(err)
				}
				current := read()
				if current.CheckSession != probe || current.ChecksStarted != 1 || current.ProviderStarted {
					t.Fatalf("probe must have a durable receipt before prompting: %+v", current)
				}
				checks.cleanup(ctx)
				if tc.cancel {
					if err := store.CancelQuota(agentID, episode, current.Revision, token); err != nil {
						t.Fatal(err)
					}
				}
				return runtime.QuotaCheckOutcome{Outcome: state.QuotaCheckReady, SessionID: probe, Cleaned: true}
			}
			checks.run(t.Context(), read(), spec)
			got := read()
			if got.State != tc.want || got.CheckReady == tc.cancel || got.CheckSession != "" ||
				got.ChecksStarted != 1 || got.ProviderStarted {
				t.Fatalf("unexpected check settlement: %+v", got)
			}
			if !tc.cancel {
				changed := spec
				changed.ModelID = "different-model"
				if got.NextAction != state.QuotaActionContinue || !checks.matches(got, spec) || checks.matches(got, changed) {
					t.Fatalf("ready authorization must remain tied to the checked selection: %+v", got)
				}
			}
		})
	}
}
