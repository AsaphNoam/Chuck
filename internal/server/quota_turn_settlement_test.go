package server

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// FS-01.R40/R48/R49/R59 and TS-04.R87: only applicable normalized
// evidence and an exact current selection can authorize automatic recovery.
func TestR80TerminalEvidenceRecoveryPolicy(t *testing.T) {
	known := fixtureAntigravitySelection(state.AntigravityQuotaKnownReset)
	isolated := fixtureAntigravitySelection(state.AntigravityQuotaIsolatedCheck)
	future := time.Now().UTC().Truncate(time.Minute).Add(3 * time.Hour)
	past := future.Add(-4 * time.Hour)
	for _, tc := range []struct {
		name         string
		proof        state.AntigravityQuotaSelection
		current      state.AntigravityQuotaSelection
		reset        *time.Time
		source       string
		intervention bool
		disabled     bool
		wantState    string
		wantAction   string
		wantReset    bool
		wantSource   string
	}{
		{name: "snapshot reset", reset: &future, source: "snapshot", wantState: "scheduled", wantAction: "continue", wantReset: true, wantSource: "snapshot"},
		{name: "unknown provenance", reset: &future, source: "provider title", wantState: "scheduled", wantAction: "continue", wantReset: true},
		{name: "past reset", reset: &past, source: "text", wantState: "scheduled", wantAction: "check"},
		{name: "account intervention", intervention: true, wantState: "unknown_reset", wantAction: "continue"},
		{name: "policy disabled", reset: &future, source: "structured", disabled: true, wantState: "disabled", wantAction: "continue", wantReset: true, wantSource: "structured"},
		{name: "matching known reset selection", proof: known, current: known, reset: &future, source: "text", wantState: "scheduled", wantAction: "continue", wantReset: true, wantSource: "text"},
		{name: "changed known reset selection", proof: known, current: state.AntigravityQuotaSelection(known.Route() + ":" + strings.Repeat("b", 64)), reset: &future, source: "text", wantState: "unknown_reset", wantAction: "continue"},
		{name: "known route without reset", proof: known, current: known, wantState: "unknown_reset", wantAction: "continue"},
		{name: "matching isolated selection", proof: isolated, current: isolated, wantState: "scheduled", wantAction: "check"},
		{name: "withdrawn isolated selection", proof: isolated, wantState: "unknown_reset", wantAction: "continue"},
		{name: "isolated route with reset", proof: isolated, current: isolated, reset: &future, wantState: "unknown_reset", wantAction: "continue"},
		{name: "isolated route requiring intervention", proof: isolated, current: isolated, intervention: true, wantState: "unknown_reset", wantAction: "continue"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testServer(t, true)
			old := seedQuotaHTTP(t, s, "terminal-policy")
			cfg := config.DefaultConfig()
			cfg.AutoContinue = !tc.disabled
			if err := s.configStore.WriteConfig(cfg); err != nil {
				t.Fatal(err)
			}
			s.antigravityQuotaSelection = func(agentID, generation, route string) state.AntigravityQuotaSelection {
				if agentID != old.AgentID || generation != "observed-generation" || route != tc.proof.Route() {
					t.Errorf("selection lookup = %q/%q/%q", agentID, generation, route)
					return ""
				}
				return tc.current
			}
			evidence := &runtime.QuotaEvidence{
				FailureID: "failure", ResetAt: tc.reset, ResetSource: tc.source,
				Intervention: tc.intervention, AntigravitySelection: tc.proof,
			}
			if err := s.quota.SettleTurn(old.AgentID, "observed-generation", "observed-turn", evidence, false); err != nil {
				t.Fatal(err)
			}
			q := readR80TerminalQuota(t, s, old.AgentID)
			if q.EpisodeID == old.EpisodeID || q.SourceGeneration != "observed-generation" ||
				q.ExecutingTurn != "observed-turn" || q.Owner.Kind != "ordinary" || q.AntigravitySelection != tc.proof {
				t.Fatalf("terminal observation lost its identity: %+v", q)
			}
			if q.State != tc.wantState || q.NextAction != tc.wantAction || q.ResetSource != tc.wantSource ||
				(q.ResetAt != nil) != tc.wantReset || tc.wantReset && !q.ResetAt.Equal(future) {
				t.Fatalf("terminal observation = %+v, want %s/%s, reset present %t from %q", q, tc.wantState, tc.wantAction, tc.wantReset, tc.wantSource)
			}
			switch {
			case tc.wantState == "scheduled" && tc.wantAction == "continue":
				if q.DueAt == nil || !q.DueAt.Equal(future.Add(time.Minute)) {
					t.Fatalf("continuation due = %v, want reset + one minute", q.DueAt)
				}
			case tc.wantAction == "check":
				if q.DueAt == nil || !q.DueAt.Equal(q.ObservedAt.Add(time.Hour)) || q.ChecksStarted != 0 {
					t.Fatalf("first check did not wait an hour with full allowance: %+v", q)
				}
			default:
				if q.DueAt != nil {
					t.Fatalf("unscheduled interruption has due time %v", q.DueAt)
				}
			}
			if q.NoticeKey != "" || q.ProviderStarted || q.SuccessConfirmed {
				t.Fatalf("observing quota claimed delivery: %+v", q)
			}
		})
	}
}

// FS-01.R42 and TS-10.R39: quota and exact interrupted input binding commit
// together. Neither a failed policy read nor a failed binding can replace the
// current episode. Recovery status is read through the input recovery boundary.
func TestR80TerminalEvidenceCommitsWithExactInput(t *testing.T) {
	s := testServer(t, true)
	old := seedQuotaHTTP(t, s, "terminal-input")
	for _, id := range []string{"prompt", "steer", "unrelated"} {
		action := "prompt"
		if id == "steer" {
			action = "steer"
		}
		if err := s.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{
			AgentID: old.AgentID, RequestID: id, PayloadHash: id,
			Action: action, MessageJSON: `{"text":"fixture"}`,
		}); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string) {
		t.Helper()
		if _, err := s.stateStore.DB().Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE attachment_receipts SET delivery='unknown'`)
	evidence := &runtime.QuotaEvidence{FailureID: "input-quota", SourceRequestIDs: []string{"prompt", "steer"}}
	settle := func() error {
		return s.quota.SettleTurn(old.AgentID, "input-generation", "input-turn", evidence, false)
	}
	assertUnchanged := func() {
		t.Helper()
		var bound int
		if err := s.stateStore.DB().QueryRow(`SELECT count(*) FROM attachment_receipts WHERE agent_id=? AND quota_chain_id<>''`, old.AgentID).Scan(&bound); err != nil || bound != 0 {
			t.Fatalf("failed settlement retained %d input bindings, err=%v", bound, err)
		}
		if got := readR80TerminalQuota(t, s, old.AgentID); !reflect.DeepEqual(got, old) {
			t.Fatalf("failed terminal settlement changed current quota: %+v", got)
		}
		for _, id := range []string{"prompt", "steer", "unrelated"} {
			assertQuotaInputRecovery(t, s, old.AgentID, id, "offered")
		}
	}

	if err := os.WriteFile(filepath.Join(s.configStore.Home(), "config.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := settle(); !errors.Is(err, config.ErrCorrupt) {
		t.Fatalf("unreadable policy error = %v, want corrupt config", err)
	}
	assertUnchanged()
	if err := s.configStore.WriteConfig(config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	exec(`CREATE TRIGGER reject_second_input BEFORE UPDATE OF quota_chain_id ON attachment_receipts
WHEN NEW.request_id='steer' BEGIN SELECT RAISE(ABORT, 'second input bind denied'); END`)
	if err := settle(); err == nil || !strings.Contains(err.Error(), "second input bind denied") {
		t.Fatalf("interrupted binding error = %v", err)
	}
	assertUnchanged()
	exec(`DROP TRIGGER reject_second_input`)
	if err := settle(); err != nil {
		t.Fatal(err)
	}
	got := readR80TerminalQuota(t, s, old.AgentID)
	if got.EpisodeID == old.EpisodeID || got.ExecutingTurn != "input-turn" || got.State != "scheduled" ||
		got.NextAction != "check" || got.DueAt == nil || !got.DueAt.Equal(got.ObservedAt.Add(time.Hour)) {
		t.Fatalf("retry did not commit the interrupted turn: %+v", got)
	}
	assertQuotaInputRecovery(t, s, old.AgentID, "prompt", "pending")
	assertQuotaInputRecovery(t, s, old.AgentID, "steer", "pending")
	assertQuotaInputRecovery(t, s, old.AgentID, "unrelated", "offered")

	// FS-01.R42 and TS-04.R88: manual success clears the quota block
	// without marking the interrupted input delivered by automation.
	if err := s.stateStore.CancelQuota(got.AgentID, got.EpisodeID, got.Revision, got.AttemptToken); err != nil {
		t.Fatal(err)
	}
	if err := s.stateStore.BindQuotaManualTurn(got.AgentID, "generation", "manual-turn"); err != nil {
		t.Fatal(err)
	}
	if err := s.quota.SettleTurn(got.AgentID, "generation", "manual-turn", nil, true); err != nil {
		t.Fatal(err)
	}
	resolved := readR80TerminalQuota(t, s, got.AgentID)
	if resolved.State != "continued" || resolved.EpisodeID != got.EpisodeID || resolved.NoticeKey != "" {
		t.Fatalf("manual success did not clear quota quietly: %+v", resolved)
	}
	for _, id := range []string{"prompt", "steer", "unrelated"} {
		assertQuotaInputRecovery(t, s, got.AgentID, id, "offered")
	}
}

// FS-01.R41/R43: a later reliable reset can upgrade the same episode.
// Replaying either observation after explicit cancellation has no effect.
func TestR80TerminalEvidenceReplayKeepsCancelledEpisode(t *testing.T) {
	s := testServer(t, true)
	old := seedQuotaHTTP(t, s, "terminal-replay")
	evidence := runtime.QuotaEvidence{FailureID: "same-failure", Revision: 1}
	settle := func(e runtime.QuotaEvidence) {
		t.Helper()
		if err := s.quota.SettleTurn(old.AgentID, "generation", "next-turn", &e, false); err != nil {
			t.Fatal(err)
		}
	}
	settle(evidence)
	unknown := readR80TerminalQuota(t, s, old.AgentID)
	later := evidence
	reset := time.Now().UTC().Truncate(time.Minute).Add(3 * time.Hour)
	later.Revision, later.ResetAt, later.ResetSource = 2, &reset, "structured"
	settle(later)
	upgraded := readR80TerminalQuota(t, s, old.AgentID)
	if unknown.NextAction != "check" || upgraded.EpisodeID != unknown.EpisodeID ||
		upgraded.NextAction != "continue" || upgraded.DueAt == nil || !upgraded.DueAt.Equal(reset.Add(time.Minute)) {
		t.Fatalf("later evidence changed episode or failed to upgrade: before %+v after %+v", unknown, upgraded)
	}
	if err := s.stateStore.CancelQuota(old.AgentID, upgraded.EpisodeID, upgraded.Revision, upgraded.AttemptToken); err != nil {
		t.Fatal(err)
	}
	cancelled := readR80TerminalQuota(t, s, old.AgentID)
	for _, replay := range []runtime.QuotaEvidence{evidence, later} {
		settle(replay)
		if got := readR80TerminalQuota(t, s, old.AgentID); !reflect.DeepEqual(got, cancelled) {
			t.Fatalf("replayed evidence changed the cancelled episode: %+v", got)
		}
	}
}

// TS-10.R43/R44: nil evidence can hold or confirm only the exact admitted
// continuation. Test each half of the tuple independently.
func TestR80TerminalOutcomeFencesContinuation(t *testing.T) {
	s := testServer(t, true)
	q := seedStartedQuotaNoticeClaim(t, s, "terminal-outcome")
	noticeCalls := 0
	s.beforeInactiveQuotaNotice = func(string) error {
		noticeCalls++
		return errors.New("unexpected notice")
	}
	for _, stale := range []struct{ generation, turn string }{
		{"old-generation", q.ContinuedTurn},
		{q.ContinuedGeneration, "old-turn"},
	} {
		for _, succeeded := range []bool{false, true} {
			if err := s.quota.SettleTurn(q.AgentID, stale.generation, stale.turn, nil, succeeded); err != nil {
				t.Fatalf("stale terminal callback: %v", err)
			}
			if got := readR80TerminalQuota(t, s, q.AgentID); !reflect.DeepEqual(got, q) {
				t.Fatalf("stale terminal callback changed the claim: %+v", got)
			}
		}
	}
	if err := s.quota.SettleTurn(q.AgentID, q.ContinuedGeneration, q.ContinuedTurn, nil, false); err != nil {
		t.Fatal(err)
	}
	got := readR80TerminalQuota(t, s, q.AgentID)
	if got.State != "needs_attention" || got.ReasonCode != "non_quota_failure" ||
		got.EpisodeID != q.EpisodeID || got.SuccessConfirmed || got.NoticeKey != "" || noticeCalls != 0 {
		t.Fatalf("matching non-quota failure = %+v, %d notice calls", got, noticeCalls)
	}
}

func readR80TerminalQuota(t *testing.T, s *Server, id string) state.QuotaIntent {
	t.Helper()
	q, err := s.stateStore.GetQuota(id)
	if err != nil {
		t.Fatal(err)
	}
	return q
}
