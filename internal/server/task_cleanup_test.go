package server

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func confirmCleanupTestAssignment(t *testing.T, store *state.Store, taskID, generation, claim string) state.Task {
	t.Helper()
	reservation := state.TaskReservation{
		AgentID: "a_owner", Generation: generation, AttemptID: "attempt-" + generation, Claim: claim,
	}
	if _, ok, _, err := store.AdmitReadyTask(taskID, reservation, 1); err != nil || !ok {
		t.Fatalf("admit %s: ok=%v err=%v", generation, ok, err)
	}
	task, ok, err := store.ConfirmTaskExecution(taskID, reservation.AttemptID, generation, "first-turn")
	if err != nil || !ok {
		t.Fatalf("confirm %s: ok=%v err=%v", generation, ok, err)
	}
	return task
}

func newCleanupTestChild(t *testing.T, store *state.Store, owner state.Task) state.Task {
	t.Helper()
	id, err := store.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.CreateTaskWithAttachments(state.Task{
		TaskID: id, Project: owner.Project, DisplayName: "watched child", Instruction: "child work",
		TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "agent", CreatedByAgentID: owner.AssignedAgentID,
		Arms: []state.TaskArm{{Kind: state.ArmSignal, SignalName: "hold"}},
	}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func fakeACPCleanupTestServer(t *testing.T) *Server {
	t.Helper()
	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(buildFakeACP(t))
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	return srv
}

// TS-10.R48: a borrowed runtime can lose its registry handle before its
// exit has settled. The due pass waits for the running record to clear.
func TestBorrowedTaskCleanupWaitsForExitSettlement(t *testing.T) {
	srv := testServer(t, true)
	store := srv.stateStore
	task := newLaunchTask(t, srv, "borrowed reporter losing its handle")
	owner := confirmCleanupTestAssignment(t, store, task.TaskID, "generation", state.ClaimBorrowed)
	now := time.Now()
	if err := store.WriteAgent(state.Agent{AgentID: owner.AssignedAgentID, Interface: "chat", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteRunning(state.RunningEntry{
		AgentID: owner.AssignedAgentID, Generation: owner.AssignedGeneration, Interface: "chat", StartedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordBoundAgentTaskResult(task.TaskID, owner.AssignedAgentID, owner.AssignedGeneration,
		owner.ExecutionHandle, owner.ExecutionTurn, state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "done"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.tasks.ReconcileDueTaskCleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	retained, err := store.ReadTask(task.TaskID)
	if err != nil || !retained.PendingRelease || retained.RuntimeClaim != state.ClaimBorrowed ||
		retained.CleanupNextRetryAt == nil || retained.CleanupFailureCount != 0 {
		t.Fatalf("cleanup released the unregistered generation before exit settled: %+v, %v", retained, err)
	}
	if err := store.DeleteRunningRetainingSession(owner.AssignedAgentID, owner.AssignedGeneration); err != nil {
		t.Fatal(err)
	}
	if err := store.DeferTaskCleanup(task.TaskID, now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := srv.tasks.ReconcileDueTaskCleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	settled, err := store.ReadTask(task.TaskID)
	if err != nil || settled.PendingRelease || settled.RuntimeClaim != "" || settled.Outcome != state.OutcomeSuccess {
		t.Fatalf("cleanup did not settle after exit: %+v, %v", settled, err)
	}
}

// TS-10.R35/R48: cancellation contends with the real lifecycle gate and
// retries without spending a failure or resetting an earlier failure streak.
func TestTaskCleanupDefersLifecycleContention(t *testing.T) {
	srv := fakeACPCleanupTestServer(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")
	task := newLaunchTask(t, srv, "cancel during lifecycle transition")
	srv.dispatchReadyTasks(t.Context())
	owner := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
	id := owner.AssignedAgentID
	// The task can be running while its launch still holds the lifecycle claim.
	waitFor(t, func() bool { return srv.claimLifecycle(id) })
	release := sync.OnceFunc(func() { srv.releaseLifecycle(id) })
	defer release()
	cancelled, err := srv.tasks.CancelTask(t.Context(), task.TaskID, nil)
	if err != nil || !cancelled.PendingRelease || cancelled.CleanupFailureCount != 0 ||
		cancelled.CleanupNextRetryAt == nil || !srv.registry.Owns(id) {
		t.Fatalf("lifecycle contention was counted as a stop failure: %+v, %v", cancelled, err)
	}
	failed, err := srv.stateStore.RecordTaskCleanupFailureClassified(task.TaskID, "release",
		"release:"+task.TaskID+":"+owner.AssignedGeneration, errors.New("prior stop timeout"), false)
	if err != nil {
		t.Fatal(err)
	}
	retry := func() state.Task {
		t.Helper()
		if err := srv.stateStore.DeferTaskCleanup(task.TaskID, time.Now().Add(-time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := srv.tasks.ReconcileDueTaskCleanup(t.Context()); err != nil {
			t.Fatal(err)
		}
		row, err := srv.stateStore.ReadTask(task.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	busy := retry()
	if !busy.PendingRelease || busy.RuntimeClaim != state.ClaimCreated ||
		busy.CleanupFailureCount != 1 || busy.CleanupLastError != failed.CleanupLastError ||
		busy.CleanupFirstFailureAt == nil || !busy.CleanupFirstFailureAt.Equal(*failed.CleanupFirstFailureAt) ||
		busy.CleanupNextRetryAt == nil || !busy.CleanupNextRetryAt.After(time.Now()) || busy.AttentionReason != "" {
		t.Fatalf("busy retry changed the failure streak or released the runtime: %+v", busy)
	}
	release()
	settled := retry()
	if settled.PendingRelease || settled.RuntimeClaim != "" || settled.CleanupFailureCount != 0 ||
		settled.Outcome != state.OutcomeCancelled || srv.registry.Owns(id) {
		t.Fatalf("cleanup did not settle after lifecycle release: %+v", settled)
	}
}
