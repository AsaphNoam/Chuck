package server

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestQuotaCheckSettlementFencesLateReadyAfterCancel(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cancel  bool
		locked  bool
		replace bool
		want    string
	}{
		{name: "ready", want: state.QuotaScheduled},
		{name: "cancelled during probe", cancel: true, want: state.QuotaCancelled},
		{name: "ready after locked settlement", locked: true, want: state.QuotaScheduled},
		{name: "cancel before retry", locked: true, cancel: true, want: state.QuotaCancelled},
		{name: "replace before retry", locked: true, replace: true, want: state.QuotaScheduled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const agentID, episode, token, probe = "a_check", "episode", "attempt", "probe"
			home := t.TempDir()
			store, err := state.Open(home)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			now := time.Now().UTC().Truncate(time.Second)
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
			var unlock func()
			probes := 0
			checks.runCheck = func(ctx context.Context, launched runtime.QuotaCheckSpec) runtime.QuotaCheckOutcome {
				probes++
				if err := launched.OnSessionCreated(probe); err != nil {
					t.Fatal(err)
				}
				current := read()
				if current.CheckSession != probe || current.ChecksStarted != 1 || current.ProviderStarted {
					t.Fatalf("probe must have a durable receipt before prompting: %+v", current)
				}
				checks.cleanup(ctx)
				if tc.cancel && !tc.locked {
					if err := store.CancelQuota(agentID, episode, current.Revision, token); err != nil {
						t.Fatal(err)
					}
				}
				if tc.locked {
					unlock = lockQuotaSettlement(t, store, home)
				}
				return runtime.QuotaCheckOutcome{Outcome: state.QuotaCheckReady, SessionID: probe, Cleaned: true}
			}
			if !checks.reserve(agentID) {
				t.Fatal("check reservation refused")
			}
			checks.run(t.Context(), read(), spec)
			if tc.locked {
				unlock()
				if tc.cancel {
					q := read()
					if err := store.CancelQuota(agentID, episode, q.Revision, token); err != nil {
						t.Fatal(err)
					}
				}
				if tc.replace {
					reset := now.Add(time.Hour)
					due := reset.Add(state.QuotaResetBuffer)
					if _, err := store.ObserveQuota(state.QuotaObservation{
						AgentID: agentID, EpisodeID: "successor", SourceGeneration: "new-generation", ExecutingTurn: "new-turn",
						Owner: state.QuotaOwner{Kind: "ordinary"}, ObservedAt: now, State: state.QuotaScheduled,
						ResetAt: &reset, DueAt: &due, ResetSource: "structured",
					}); err != nil {
						t.Fatal(err)
					}
				}
				checks.cleanup(t.Context())
				checks.cleanup(t.Context())
			}
			got := read()
			if tc.replace {
				if got.EpisodeID != "successor" || got.State != tc.want || got.CheckReady || got.ChecksStarted != 0 ||
					got.CheckSession != "" || got.DueAt == nil || !got.DueAt.Equal(now.Add(time.Hour+state.QuotaResetBuffer)) || probes != 1 {
					t.Fatalf("late settlement altered successor: %+v", got)
				}
				return
			}
			if got.State != tc.want || got.CheckReady == tc.cancel || got.CheckSession != "" ||
				got.ChecksStarted != 1 || got.ProviderStarted || probes != 1 {
				t.Fatalf("unexpected check settlement: %+v", got)
			}
			if !tc.cancel {
				changed := spec
				changed.ModelID = "different-model"
				due, err := store.DueQuotaIntents(time.Now().UTC(), state.MaxQuotaDueBatch)
				if err != nil || len(due) != 1 || due[0].AgentID != agentID || got.CheckStarted || got.AttemptToken != "" ||
					got.NextAction != state.QuotaActionContinue || !checks.matches(got, spec) || checks.matches(got, changed) {
					t.Fatalf("ready authorization must remain tied to the checked selection: %+v", got)
				}
			}
		})
	}
}

func lockQuotaSettlement(t *testing.T, store *state.Store, home string) func() {
	t.Helper()
	locker, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = locker.Close() })
	if _, err := store.DB().Exec("PRAGMA busy_timeout=10"); err != nil {
		t.Fatal(err)
	}
	if _, err := locker.DB().Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := locker.DB().Exec("ROLLBACK"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestQuotaCheckCleanupAfterPromptRefusalAndRestart(t *testing.T) {
	home := t.TempDir()
	store, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const agentID, episode, token, probe = "a_cancel", "episode", "attempt", "refused-probe"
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
	if err := store.StartQuotaCheck(agentID, episode, q.Revision+1, token, "codex-acp"); err != nil {
		t.Fatal(err)
	}
	started, err := store.GetQuota(agentID)
	if err != nil {
		t.Fatal(err)
	}
	creating := runtime.QuotaCheckSpec{BackendType: "codex-acp", ModelID: "creating-selection"}
	checks := quotaCheckSettlement{
		store: store,
		log:   slog.New(slog.DiscardHandler),
		runCheck: func(_ context.Context, launched runtime.QuotaCheckSpec) runtime.QuotaCheckOutcome {
			if err := store.CancelQuota(agentID, episode, started.Revision, token); err != nil {
				t.Fatal(err)
			}
			if err := launched.OnSessionCreated(probe); !errors.Is(err, state.ErrQuotaConflict) {
				t.Fatalf("invalidated check received prompt authorization: %v", err)
			}
			cancelled, err := store.GetQuota(agentID)
			if err != nil || cancelled.State != state.QuotaCancelled || cancelled.CheckSession != probe {
				t.Fatalf("refused callback lost cleanup ownership: %+v, %v", cancelled, err)
			}
			// The runtime returns the ID even if the callback and native disposal fail.
			return runtime.QuotaCheckOutcome{Outcome: state.QuotaCheckFailed, SessionID: probe}
		},
	}
	if !checks.reserve(agentID) {
		t.Fatal("check reservation refused")
	}
	checks.run(t.Context(), started, creating)
	attempts := 0
	checks.disposeSession = func(_ context.Context, spec runtime.QuotaCheckSpec, session string) error {
		attempts++
		if session != probe || spec.BackendType != creating.BackendType || spec.ModelID != creating.ModelID {
			t.Fatalf("cleanup lost the creating selection or exact session: %q, %+v", session, spec)
		}
		return errors.New("provider unavailable")
	}
	checks.cleanup(t.Context())
	if attempts != 1 {
		t.Fatalf("in-process exact cleanup attempts = %d, want 1", attempts)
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
	var unlock func()
	restarted := quotaCheckSettlement{
		store: reopened,
		log:   slog.New(slog.DiscardHandler),
		touch: func(string) {},
		checkSpec: func(string) (runtime.QuotaCheckSpec, error) {
			return runtime.QuotaCheckSpec{BackendType: "claude-acp"}, nil
		},
		disposeSession: func(_ context.Context, spec runtime.QuotaCheckSpec, session string) error {
			attempts++
			if session != probe || spec.BackendType != creating.BackendType {
				t.Fatalf("restarted cleanup targeted %q with backend %q", session, spec.BackendType)
			}
			unlock = lockQuotaSettlement(t, reopened, home)
			return nil
		},
	}
	restarted.cleanup(t.Context())
	if unlock == nil {
		t.Fatal("restart did not retry the exact disposal")
	}
	unlock()
	restarted.cleanup(t.Context()) // wrap the cursor back to the unresolved receipt
	restarted.cleanup(t.Context())
	got, err := reopened.GetQuota(agentID)
	if err != nil || attempts != 2 || got.State != state.QuotaCancelled || got.CheckSession != "" ||
		got.CheckReady || got.ChecksStarted != 1 || got.ProviderStarted || got.DueAt != nil {
		t.Fatalf("restart did not clean exactly once and preserve cancellation: %+v attempts=%d err=%v", got, attempts, err)
	}
}
