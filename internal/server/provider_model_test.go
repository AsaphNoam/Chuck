package server

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// ARCH-POST027-3 (FS-03.R124, TS-04.R118): after an accepted refusal
// fallback, the provider's mid-turn config_option_update moves the chat
// header, the quota selection and the saved resume selection to that model.
func TestProviderFallbackModelReachesHeaderQuotaAndResume(t *testing.T) {
	srv, ts, frames := questionServer(t, map[string]string{
		"FAKEACP_SCENARIO": "model_fallback", "FAKEACP_FALLBACK_MODEL": "opus",
	})
	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	agent, err := srv.stateStore.ReadAgent(agentID)
	if err != nil || agent.Model != "sonnet" {
		t.Fatalf("launched model = %q (%v), want sonnet; launch configuration must not record a change", agent.Model, err)
	}
	if resp, body := post(t, ts.URL+"/api/sessions/"+agentID+"/prompt", map[string]string{"text": "retry"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt = %d: %s", resp.StatusCode, body)
	}
	waitForEventType(t, frames, runtime.EvTurnEnd)

	deadline := time.Now().Add(5 * time.Second)
	for {
		agent, err = srv.stateStore.ReadAgent(agentID)
		if err == nil && agent.Model == "opus" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("header model = %q (%v), want opus", agent.Model, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	snap, err := srv.stateStore.ReadSession(agentID)
	if err != nil || snap.Model != "opus" || snap.ExecutionContract == nil ||
		snap.ExecutionContract.Model != "opus" || snap.ExecutionContract.ProviderModelID() != "opus" {
		t.Fatalf("resume selection = %+v / %+v (%v), want opus", snap.Model, snap.ExecutionContract, err)
	}
	spec, err := srv.quotaCheckSpec(agentID)
	if err != nil || spec.ModelID != "opus" {
		t.Fatalf("quota selection model = %q (%v), want opus", spec.ModelID, err)
	}
}

// A report for a value outside the catalogue, or from a replaced generation,
// leaves the recorded selection alone.
func TestProviderModelReportIgnoredWhenUnnamedOrStale(t *testing.T) {
	srv, ts, _ := questionServer(t, nil)
	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	running, err := srv.stateStore.ReadRunning(agentID)
	if err != nil {
		t.Fatal(err)
	}
	srv.recordProviderModel(runtime.ModelObservation{AgentID: agentID, Generation: running.Generation, Value: "claude-unlisted-9"})
	srv.recordProviderModel(runtime.ModelObservation{AgentID: agentID, Generation: "g_old", Value: "opus"})
	if agent, err := srv.stateStore.ReadAgent(agentID); err != nil || agent.Model != "sonnet" {
		t.Fatalf("model = %q (%v), want sonnet", agent.Model, err)
	}
	snap, err := srv.stateStore.ReadSession(agentID)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.RecordProviderModel(agentID, "g_old", "opus", "", false, *snap.ExecutionContract); !errors.Is(err, state.ErrGenerationReplaced) {
		t.Fatalf("stale generation write = %v, want ErrGenerationReplaced", err)
	}
}

// sameInstant compares two RFC3339 timestamps chronologically: the session
// index stores fixed-width milliseconds (ARCH-POST027-6).
func sameInstant(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339Nano, a)
	tb, errB := time.Parse(time.RFC3339Nano, b)
	return errA == nil && errB == nil && ta.Equal(tb)
}
