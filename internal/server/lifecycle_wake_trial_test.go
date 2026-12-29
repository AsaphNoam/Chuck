package server

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestTaskReleaseFencesOrphanByRecordedGeneration(t *testing.T) {
	srv := testServer(t, true)
	const id = "a_release"
	cmd := exec.Command("sleep", "20")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
	})
	now := time.Now().UTC()
	if err := srv.stateStore.WriteAgent(state.Agent{AgentID: id, Interface: "chat", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	birth := runtime.ProcessBirth(cmd.Process.Pid)
	if err := srv.stateStore.WriteRunning(state.RunningEntry{
		AgentID: id, PID: cmd.Process.Pid, ProcessBirth: birth, Interface: "chat", Generation: "current", StartedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	task := state.Task{AssignedAgentID: id, AssignedGeneration: "old", PendingYield: true}
	if settled, err := srv.tasks.StopTaskRuntime(t.Context(), task, "ending"); !settled || err != nil {
		t.Fatalf("obsolete obligation did not settle: %v, %v", settled, err)
	}
	row, err := srv.stateStore.ReadRunning(id)
	if err != nil || row.Generation != "current" || runtime.ClassifyProcess(row.PID, row.ProcessBirth) != runtime.ProcessOwned {
		t.Fatalf("obsolete obligation affected the orphan: %+v, %v", row, err)
	}
	task.AssignedGeneration = row.Generation
	if settled, err := srv.tasks.StopTaskRuntime(t.Context(), task, "ending"); !settled || err != nil {
		t.Fatalf("matching obligation did not reap the orphan: %v, %v", settled, err)
	}
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatal("matching orphan survived")
	}
	if _, err := srv.stateStore.ReadRunning(id); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("orphan running record remained: %v", err)
	}
}

func TestStoppedMailSpendsOpportunityBeforeCheckoutRefusal(t *testing.T) {
	srv, ts, prompts := activationTestServer(t)
	id := launchThenStop(t, srv, ts)
	snapshot, err := srv.stateStore.ReadSession(id)
	if err != nil {
		t.Fatal(err)
	}
	release, ae := srv.execution.BeginCheckoutRemoval(snapshot.Cwd)
	if ae != nil {
		t.Fatal(ae)
	}
	insertMail(t, srv, id, "keep this message unread")
	pending := pendingActivations(t, srv, id)
	if len(pending) != 1 {
		release()
		t.Fatalf("mail opportunity before checkout refusal = %+v", pending)
	}
	srv.executeMailActivation(context.Background(), pending[0])
	release()

	if pending := pendingActivations(t, srv, id); len(pending) != 0 {
		t.Fatalf("checkout refusal left a replayable mail opportunity: %+v", pending)
	}
	srv.executeMailActivation(context.Background(), pending[0])
	if srv.registry.Owns(id) || srv.lifecycleInFlight(id) || promptCount(t, prompts) != 0 {
		t.Fatal("refused mail wake left a runtime or claim, or reached the provider")
	}
	unread, err := srv.stateStore.ListMessages(id, true, 0)
	if err != nil || len(unread) != 1 || unread[0].Body != "keep this message unread" {
		t.Fatalf("unread mail after checkout refusal: %+v, %v", unread, err)
	}
}

func TestSupersededQuotaResumeDiscardsOnlyItsGeneration(t *testing.T) {
	srv, ts, prompts := activationTestServer(t)
	dir := t.TempDir()
	load, proceed := filepath.Join(dir, "load"), filepath.Join(dir, "proceed")
	fixtureQuotaBackend(t, srv, "antigravity-acp", map[string]string{
		"FAKEACP_LOAD_DUMP": load, "FAKEACP_LOAD_HOLD_FILE": proceed,
	})
	id := launchQuotaFixture(t, ts)
	oldGeneration := srv.registry.Generation(id)
	if ae := srv.stopAgent(t.Context(), id); ae != nil {
		t.Fatal(ae)
	}
	proof := fixtureAntigravitySelection(state.AntigravityQuotaKnownReset)
	srv.antigravityQuotaSelection = func(agentID, generation, route string) state.AntigravityQuotaSelection {
		if agentID == id && route == state.AntigravityQuotaKnownReset {
			return proof
		}
		return ""
	}
	now := time.Now().UTC()
	due := now.Add(-time.Second)
	original, err := srv.stateStore.ObserveOwnedQuota(state.QuotaObservation{
		AgentID: id, EpisodeID: "old", SourceGeneration: oldGeneration, ExecutingTurn: "old-turn",
		ObservedAt: now.Add(-time.Hour), State: state.QuotaScheduled,
		ResetAt: quotaResetFor(due), DueAt: &due, AntigravitySelection: proof,
	})
	if err != nil {
		t.Fatal(err)
	}
	type stopObservation struct {
		generation string
		policyFree bool
	}
	stopped := make(chan stopObservation, 1)
	srv.registry.SetExitHook(func(agentID, generation, cause string, ending runtime.TurnOutcome) {
		if agentID == id && cause == "requested_stop" {
			policyFree := make(chan struct{})
			go srv.quota.WithPolicyChange(func() {
				srv.configMu.Lock()
				srv.configMu.Unlock()
				close(policyFree)
			})
			select {
			case <-policyFree:
				stopped <- stopObservation{generation, true}
			case <-time.After(time.Second):
				stopped <- stopObservation{generation, false}
			}
		}
		srv.handleAgentExit(agentID, generation, cause, ending)
	})

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.quota.StartContinuation(ctx, original)
	}()
	defer func() { cancel(); <-done }()
	waitUntil := func(phase string, ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case <-ctx.Done():
				t.Fatalf("quota resume never reached %s", phase)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	waitUntil("session/load", func() bool {
		_, err := os.Stat(load)
		return err == nil
	})

	var generation string
	var replacement state.QuotaIntent
	srv.quota.WithPolicyChange(func() {
		if err := os.WriteFile(proceed, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		waitUntil("registry publication", func() bool {
			generation = srv.registry.Generation(id)
			return srv.registry.Owns(id)
		})
		later := now.Add(time.Hour)
		replacement, err = srv.stateStore.ObserveOwnedQuota(state.QuotaObservation{
			AgentID: id, EpisodeID: "replacement", SourceGeneration: generation, ExecutingTurn: "replacement-turn",
			ObservedAt: now, State: state.QuotaScheduled,
			ResetAt: quotaResetFor(later), DueAt: &later, AntigravitySelection: proof,
		})
		if err != nil {
			t.Fatal(err)
		}
		cancel()
	})
	<-done

	select {
	case observed := <-stopped:
		if observed.generation != generation || generation == oldGeneration || !observed.policyFree {
			t.Fatalf("discard targeted the wrong execution or held policy locks: %+v", observed)
		}
	default:
		t.Fatal("invalidated resumed process did not stop")
	}
	if _, err := srv.stateStore.ReadRunning(id); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("discard left a running row: %v", err)
	}
	if _, err := os.Stat(srv.execution.MessagingMCPConfigPath(id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discard left messaging registration: %v", err)
	}
	got, err := srv.stateStore.GetQuota(id)
	if err != nil || got.EpisodeID != replacement.EpisodeID || got.Revision != replacement.Revision ||
		got.State != state.QuotaScheduled || got.ProviderStarted || got.NoticeConfirmed || promptCount(t, prompts) != 0 {
		t.Fatalf("discard changed the replacement schedule or sent work: %+v, %v", got, err)
	}
	if ae := srv.resumeSession(t.Context(), id, resumeOverride{}); ae != nil {
		t.Fatal(ae)
	}
	successor := srv.registry.Generation(id)
	token := readMessagingToken(t, srv, id)
	if !srv.claimLifecycle(id) {
		t.Fatal("discard failed to release its lifecycle claim")
	}
	if err := srv.execution.StopFailedStartGeneration(id, generation); err != nil {
		t.Fatal(err)
	}
	srv.releaseLifecycle(id)
	if got := srv.registry.Generation(id); got != successor || got == generation || !srv.registry.Owns(id) {
		t.Fatalf("obsolete discard changed the successor generation: %q", got)
	}
	if got, active := srv.messaging.Lookup(token); !active || got != id {
		t.Fatalf("obsolete discard revoked successor messaging: %q, %v", got, active)
	}
}
