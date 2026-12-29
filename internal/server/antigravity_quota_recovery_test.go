package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func fixtureAntigravitySelection(route string) state.AntigravityQuotaSelection {
	return state.AntigravityQuotaSelection(route + ":" + strings.Repeat("a", 64))
}

func fixtureQuotaBackend(t *testing.T, s *Server, backendType string, env map[string]string) {
	t.Helper()
	dir := t.TempDir()
	fake := buildFakeACP(t)
	if err := os.Symlink(fake, filepath.Join(dir, "agy")); err != nil {
		t.Fatal(err)
	}
	// The final Installed admission requires the executed file to be the one
	// the selection resolved (TS-04.R137), so the test command override runs
	// this same fake.
	s.registry.Chat().SetCommand(fake)
	env["PATH"] = dir + ":/usr/bin:/bin"
	env["FAKEACP_ANTIGRAVITY"] = "1"
	catalog, err := s.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	catalog.Backends["quota-fixture"] = config.Backend{
		Type: backendType, Name: "Quota fixture", DefaultModel: "flash",
		Models: map[string]config.Model{"flash": {Name: "Flash", Model: "gemini-3.8-flash", Env: env}},
	}
	if err := s.configStore.WriteBackends(catalog); err != nil {
		t.Fatal(err)
	}
}

func launchQuotaFixture(t *testing.T, ts *httptest.Server) string {
	t.Helper()
	resp, body := post(t, ts.URL+"/api/sessions", map[string]string{
		"role": "impl", "project": "tmpproj", "backend": "quota-fixture",
	})
	var launched sessionResponse
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(body, &launched) != nil {
		t.Fatalf("launch: %d %s", resp.StatusCode, body)
	}
	return launched.Agent.AgentID
}

func TestAntigravityLegacyQuotaHoldsBeforeResume(t *testing.T) {
	for _, initialType := range []string{"antigravity-acp", "claude-acp"} {
		t.Run(initialType, func(t *testing.T) {
			s, ts, prompts := activationTestServer(t)
			load := filepath.Join(t.TempDir(), "load.json")
			env := map[string]string{"FAKEACP_LOAD_DUMP": load, "FAKEACP_PROMPT_LOG": prompts}
			fixtureQuotaBackend(t, s, initialType, env)
			id := launchQuotaFixture(t, ts)
			gen := s.registry.Generation(id)
			if ae := s.stopAgent(context.Background(), id); ae != nil {
				t.Fatal(ae)
			}
			if initialType == "antigravity-acp" {
				agent, err := s.stateStore.ReadAgent(id)
				if err != nil {
					t.Fatal(err)
				}
				snap, err := s.stateStore.ReadSession(id)
				if err != nil {
					t.Fatal(err)
				}
				snap.ExecutionContract, snap.LaunchConfig = nil, nil
				if err := s.stateStore.RestoreSwitchSource(agent, snap); err != nil {
					t.Fatal(err)
				}
			} else {
				fixtureQuotaBackend(t, s, "antigravity-acp", env)
			}
			waitRunning(t, s, id, false)
			due := time.Now().UTC().Add(-time.Second)
			q, err := s.stateStore.ObserveOwnedQuota(state.QuotaObservation{
				AgentID: id, EpisodeID: "migrated-due", SourceGeneration: gen,
				ExecutingTurn: "legacy-turn", ObservedAt: due.Add(-2 * time.Minute),
				State: state.QuotaScheduled, ResetAt: quotaResetFor(due), DueAt: &due,
			})
			if err != nil {
				t.Fatal(err)
			}
			s.quota.StartContinuation(context.Background(), q)
			got, err := s.stateStore.GetQuota(id)
			_, loadErr := os.Stat(load)
			if err != nil || got.State != state.QuotaNeedsAttention || got.ReasonCode != "selection_unavailable" ||
				s.registry.Owns(id) || !errors.Is(loadErr, os.ErrNotExist) || promptCount(t, prompts) != 0 {
				t.Fatalf("legacy episode crossed Resume: %+v, read=%v, load=%v", got, err, loadErr)
			}
		})
	}
}

func TestAntigravityQuotaCancelFencesPendingResume(t *testing.T) {
	dump := filepath.Join(t.TempDir(), "load")
	t.Setenv("FAKEACP_LOAD_DUMP", dump)
	t.Setenv("FAKEACP_LOAD_HANG", "1")
	s, ts, prompts := activationTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	fixtureQuotaBackend(t, s, "antigravity-acp", map[string]string{"FAKEACP_LOAD_DUMP": dump, "FAKEACP_LOAD_HANG": "1"})
	id := launchQuotaFixture(t, ts)
	if ae := s.stopAgent(ctx, id); ae != nil {
		t.Fatal(ae)
	}
	proof := fixtureAntigravitySelection(state.AntigravityQuotaKnownReset)
	s.antigravityQuotaSelection = func(agentID, generation, route string) state.AntigravityQuotaSelection {
		if agentID == id && generation == "" && route == state.AntigravityQuotaKnownReset {
			return proof
		}
		return ""
	}
	due := time.Now().UTC().Add(-time.Second)
	q, err := s.stateStore.ObserveOwnedQuota(state.QuotaObservation{AgentID: id, EpisodeID: "cancel-during-resume",
		SourceGeneration: "source-fixture", ExecutingTurn: "interrupted", ObservedAt: due.Add(-2 * time.Minute),
		State: state.QuotaScheduled, ResetAt: quotaResetFor(due), DueAt: &due, AntigravitySelection: proof})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.quota.StartContinuation(ctx, q)
	}()
	defer func() { cancel(); <-done }()
	for {
		if _, err := os.Stat(dump); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("resume did not reach the provider")
		case <-time.After(10 * time.Millisecond):
		}
	}
	claimed, err := s.stateStore.GetQuota(id)
	if err != nil || claimed.State != state.QuotaClaimed || claimed.ProviderStarted {
		t.Fatalf("unexpected claim: %+v, %v", claimed, err)
	}
	cancelTarget := func(revision int64) *httptest.ResponseRecorder {
		return quotaHTTP(t, s, http.MethodPost, "/api/sessions/"+id+"/cancel", fmt.Sprintf(
			`{"target":"quota_continuation","episode_id":"%s","revision":%d}`, q.EpisodeID, revision))
	}
	if refused := cancelTarget(q.Revision); refused.Code != http.StatusConflict {
		t.Fatalf("stale target was accepted: %d %s", refused.Code, refused.Body)
	}
	if current, err := s.stateStore.GetQuota(id); err != nil || current.Revision != claimed.Revision {
		t.Fatalf("refusal changed bound claim: %+v, %v", current, err)
	}
	if accepted := cancelTarget(claimed.Revision); accepted.Code != http.StatusAccepted ||
		!strings.Contains(accepted.Body.String(), `"cancelled":true`) {
		t.Fatalf("current target was refused: %d %s", accepted.Code, accepted.Body)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("accepted cancellation did not interrupt Resume")
	}
	if current, err := s.stateStore.GetQuota(id); err != nil || current.State != state.QuotaCancelled ||
		current.ProviderStarted || s.registry.Owns(id) || promptCount(t, prompts) != 0 {
		t.Fatalf("cancelled claim resumed or dispatched: %+v, %v", current, err)
	}
}

// Inject qualification at Chuck's selection boundary and count original work
// on ACP. No fake message purports to be a native Antigravity receipt.
func TestAntigravityQuotaContinuationQualificationAndResume(t *testing.T) {
	for _, scenario := range []struct {
		name, route, qualified string
		changeAfterResume      bool
		allow                  bool
		checkFault             string
	}{
		{"known reset qualifies", state.AntigravityQuotaKnownReset, state.AntigravityQuotaKnownReset, false, true, ""},
		{"check qualifies", state.AntigravityQuotaIsolatedCheck, state.AntigravityQuotaIsolatedCheck, false, true, ""},
		{"wrong provider receipt", state.AntigravityQuotaIsolatedCheck, state.AntigravityQuotaIsolatedCheck, false, false, "provider"},
		{"wrong selection receipt", state.AntigravityQuotaIsolatedCheck, state.AntigravityQuotaIsolatedCheck, false, false, "selection"},
		{"wrong recovery route receipt", state.AntigravityQuotaIsolatedCheck, state.AntigravityQuotaIsolatedCheck, false, false, "route"},
		{"unresolved disposal", state.AntigravityQuotaIsolatedCheck, state.AntigravityQuotaIsolatedCheck, false, false, "disposal"},
		{"known reset alone cannot qualify check", state.AntigravityQuotaIsolatedCheck, state.AntigravityQuotaKnownReset, false, false, ""},
		{"check alone cannot qualify known reset", state.AntigravityQuotaKnownReset, state.AntigravityQuotaIsolatedCheck, false, false, ""},
		{"no verifier after restart", state.AntigravityQuotaKnownReset, "", false, false, ""},
		{"known reset selection changes on Resume", state.AntigravityQuotaKnownReset, state.AntigravityQuotaKnownReset, true, false, ""},
		{"check selection changes on Resume", state.AntigravityQuotaIsolatedCheck, state.AntigravityQuotaIsolatedCheck, true, false, ""},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx := context.Background()
			s, ts, prompts := activationTestServer(t)
			load := filepath.Join(t.TempDir(), "load.json")
			fixtureQuotaBackend(t, s, "antigravity-acp", map[string]string{"FAKEACP_LOAD_DUMP": load, "FAKEACP_PROMPT_LOG": prompts})
			id := launchQuotaFixture(t, ts)
			gen := s.registry.Generation(id)
			if ae := s.stopAgent(ctx, id); ae != nil {
				t.Fatal(ae)
			}
			proof := fixtureAntigravitySelection(scenario.route)
			due := time.Now().UTC().Add(-time.Second)
			in := state.QuotaObservation{AgentID: id, EpisodeID: "qualified-fixture", SourceGeneration: gen,
				ExecutingTurn: "interrupted", ObservedAt: due.Add(-2 * time.Hour), AntigravitySelection: proof}
			if scenario.route == state.AntigravityQuotaKnownReset {
				in.State, in.ResetAt, in.DueAt = state.QuotaScheduled, quotaResetFor(due), &due
				in.ResetSource = "structured"
			} else {
				in.State, in.Check = state.QuotaUnknownReset, true
			}
			q, err := s.stateStore.ObserveOwnedQuota(in)
			if err != nil {
				t.Fatal(err)
			}
			read := func() state.QuotaIntent {
				t.Helper()
				fresh, err := s.stateStore.GetQuota(id)
				if err != nil {
					t.Fatal(err)
				}
				return fresh
			}
			if in.Check {
				// Supply a fixture check receipt with settled disposal. This
				// does not use the production Claude/Codex probe for Antigravity.
				if err := s.stateStore.ClaimQuota(id, q.EpisodeID, q.Revision, "probe-claim"); err != nil {
					t.Fatal(err)
				}
				q = read()
				backend, checked := "antigravity-acp", proof
				switch scenario.checkFault {
				case "provider":
					backend = "codex-acp"
				case "selection":
					checked = state.AntigravityQuotaSelection(scenario.route + ":" + strings.Repeat("b", 64))
				case "route":
					checked = fixtureAntigravitySelection(state.AntigravityQuotaKnownReset)
				}
				if err := s.stateStore.StartQuotaCheck(id, q.EpisodeID, q.Revision, q.AttemptToken, backend); err != nil {
					t.Fatal(err)
				}
				q = read()
				if err := s.stateStore.RecordQuotaCheckSession(id, q.EpisodeID, q.Revision, q.AttemptToken, "isolated-probe"); err != nil {
					t.Fatal(err)
				}
				if scenario.checkFault != "disposal" {
					if err := s.stateStore.ResolveQuotaCheckCleanup(id, "isolated-probe"); err != nil {
						t.Fatal(err)
					}
				}
				q = read()
				if err := s.stateStore.FinishQuotaCheck(id, q.EpisodeID, q.Revision, q.AttemptToken,
					state.QuotaCheckResult{Outcome: state.QuotaCheckReady, Cleaned: true, AntigravitySelection: checked}); err != nil {
					t.Fatal(err)
				}
				q = read()
			}
			var preflight, afterResume bool
			if scenario.qualified != "" {
				s.antigravityQuotaSelection = func(agentID, generation, route string) state.AntigravityQuotaSelection {
					if agentID != id || route != scenario.qualified {
						return ""
					}
					if !s.registry.Owns(id) {
						preflight = true
						return proof
					}
					afterResume = generation != "" && generation != gen
					if !afterResume || scenario.changeAfterResume {
						return ""
					}
					return proof
				}
			}
			s.quota.StartContinuation(ctx, q)
			if !scenario.allow {
				got := read()
				wantReason := "selection_unavailable"
				if scenario.checkFault == "disposal" {
					wantReason = "check_cleanup_failed"
				}
				_, loadErr := os.Stat(load)
				if got.State != state.QuotaNeedsAttention || got.ReasonCode != wantReason ||
					got.ProviderStarted || promptCount(t, prompts) != 0 || got.Owner.Kind != "ordinary" ||
					(!scenario.changeAfterResume && !errors.Is(loadErr, os.ErrNotExist)) ||
					afterResume != scenario.changeAfterResume || s.registry.Owns(id) != scenario.changeAfterResume {
					t.Fatalf("unqualified continuation escaped: %+v, after Resume %v", got, afterResume)
				}
				return
			}
			waitPrompts(t, prompts, 1)
			waitTurnReleased(t, s, id)
			got := read()
			if !preflight || !afterResume || got.State != state.QuotaContinued || !got.NoticeConfirmed ||
				got.SourceGeneration != gen || got.ContinuedGeneration == gen || got.AntigravitySelection != proof {
				t.Fatalf("current owner did not settle once: %+v (%v, %v)", got, preflight, afterResume)
			}
			s.quota.StartContinuation(ctx, got)
			if n := promptCount(t, prompts); n != 1 {
				t.Fatalf("replayed delivery: %d prompts", n)
			}
		})
	}
}
