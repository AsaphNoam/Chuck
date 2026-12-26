package server

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-10.R28/R29/R48: a watched result cannot release capacity or publish a
// continuation while the yielding runtime is still busy with its response.
func TestTaskCleanupPublishesContinuationAfterOwnedYieldSettles(t *testing.T) {
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	create := func(id string) state.Task {
		t.Helper()
		task, err := store.CreateTaskWithAttachments(state.Task{
			TaskID: id, Project: "project", DisplayName: id, Instruction: "work",
			TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "agent", CreatedByAgentID: "a_owner",
		}, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	owner, child := create("tk_owner"), create("tk_child")
	reservation := state.TaskReservation{AgentID: "a_owner", Generation: "generation", AttemptID: "attempt", Claim: state.ClaimCreated}
	if _, ok, _, err := store.AdmitReadyTask(owner.TaskID, reservation, 1); err != nil || !ok {
		t.Fatalf("admit owner: ok=%v err=%v", ok, err)
	}
	owner, ok, err := store.ConfirmTaskExecution(owner.TaskID, reservation.AttemptID, reservation.Generation, "waiting-turn")
	if err != nil || !ok {
		t.Fatalf("confirm owner: ok=%v err=%v", ok, err)
	}
	if _, _, err := store.WaitForTasks(owner.AssignedAgentID, owner.AssignedGeneration, owner.ExecutionHandle,
		[]state.TaskWaitObservation{{TaskID: child.TaskID, AfterRevision: child.Revision}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CancelTask(child.TaskID); err != nil {
		t.Fatal(err)
	}
	if changed, err := store.NotifyTaskWaiters(child.TaskID); err != nil ||
		len(changed) != 1 || changed[0].State == state.TaskReady {
		t.Fatalf("notify pending yield: changed=%v err=%v", changed, err)
	}
	readOwner := func() state.Task {
		t.Helper()
		task, err := store.ReadTask(owner.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	var effects []string
	var startLock sync.Mutex
	cleanup := taskCleanup{
		store: store,
		log:   slog.New(slog.DiscardHandler),
		lockStart: func(string) func() {
			startLock.Lock()
			return startLock.Unlock
		},
		stopOwned: func(_ context.Context, task state.Task, endingTurn string) (bool, error) {
			if fresh := readOwner(); !fresh.PendingYield || fresh.RuntimeClaim != state.ClaimCreated ||
				task.AssignedGeneration != owner.AssignedGeneration {
				t.Fatalf("stop called without the owned pending yield: %+v", fresh)
			}
			effects = append(effects, "stop:"+endingTurn)
			return endingTurn == "waiting-turn", nil
		},
		publishYield: func(published state.Task) {
			fresh := readOwner()
			if fresh.State != state.TaskReady || fresh.PendingYield || fresh.RuntimeClaim != "" ||
				!fresh.ContinuationPending || fresh.AssignedAgentID != owner.AssignedAgentID ||
				published.Revision != fresh.Revision || published.State != state.TaskReady {
				t.Fatalf("publication preceded committed continuation: published=%+v stored=%+v", published, fresh)
			}
			effects = append(effects, "publish")
		},
		reconcilePipeline: func(state.Task) { effects = append(effects, "reconcile") },
	}
	if err := cleanup.reconcileDueTaskCleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	if waiting := readOwner(); waiting.State == state.TaskReady || !waiting.PendingYield ||
		!waiting.ResumeNeeded || waiting.RuntimeClaim != state.ClaimCreated ||
		waiting.CleanupFailureCount != 0 || waiting.CleanupNextRetryAt == nil {
		t.Fatalf("busy yield lost its claim, watch or retry: %+v", waiting)
	}
	if !slices.Equal(effects, []string{"stop:"}) {
		t.Fatalf("busy yield effects = %v", effects)
	}
	cleanup.onTurnEnd(t.Context(), owner.AssignedAgentID, owner.AssignedGeneration, "waiting-turn")
	cleanup.onTurnEnd(t.Context(), owner.AssignedAgentID, owner.AssignedGeneration, "waiting-turn")
	if !slices.Equal(effects, []string{"stop:", "stop:waiting-turn", "publish", "reconcile"}) {
		t.Fatalf("settled yield effects = %v", effects)
	}
}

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

// TS-10.R19/R48: even when turn IDs repeat, a callback that found an old
// yield cannot authorize the stop of its successor's active reporting turn.
func TestTaskCleanupFencesTurnEndAcrossReassignment(t *testing.T) {
	srv := testServer(t, true)
	store := srv.stateStore
	task := newLaunchTask(t, srv, "yield then report")
	owner := confirmCleanupTestAssignment(t, store, task.TaskID, "old", state.ClaimCreated)
	child := newCleanupTestChild(t, store, owner)
	if _, _, err := store.WaitForTasks(owner.AssignedAgentID, owner.AssignedGeneration, owner.ExecutionHandle,
		[]state.TaskWaitObservation{{TaskID: child.TaskID, AfterRevision: child.Revision}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CancelTask(child.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.NotifyTaskWaiters(child.TaskID); err != nil {
		t.Fatal(err)
	}
	cleanup := srv.taskCleanup
	var interleaved bool
	cleanup.lockStart = func(taskID string) func() {
		unlock := srv.lockTaskStart(taskID)
		if _, err := store.CompleteTaskYield(taskID); err != nil {
			t.Fatal(err)
		}
		successor := confirmCleanupTestAssignment(t, store, taskID, "successor", state.ClaimCreated)
		if _, err := store.RecordBoundAgentTaskResult(taskID, successor.AssignedAgentID,
			successor.AssignedGeneration, successor.ExecutionHandle, successor.ExecutionTurn,
			state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "successor reporting"}); err != nil {
			t.Fatal(err)
		}
		interleaved = true
		return unlock
	}
	cleanup.stopOwned = func(_ context.Context, task state.Task, endingTurn string) (bool, error) {
		t.Fatalf("stale turn %q reached the stop gate for generation %q", endingTurn, task.AssignedGeneration)
		return false, nil
	}
	cleanup.onTurnEnd(t.Context(), owner.AssignedAgentID, owner.AssignedGeneration, owner.ExecutionTurn)
	fresh, err := store.ReadTask(task.TaskID)
	if !interleaved || err != nil || !fresh.PendingRelease || fresh.AssignedGeneration != "successor" ||
		fresh.RuntimeClaim != state.ClaimCreated {
		t.Fatalf("successor release was not retained: %+v, %v", fresh, err)
	}
}

// TS-10.R35: a due snapshot taken before permission denial carries no
// authority to retry after it. Explicit repair re-arms the retained effect.
func TestTaskCleanupRereadsUnsafeEligibility(t *testing.T) {
	srv := testServer(t, true)
	store := srv.stateStore
	task := newLaunchTask(t, srv, "unsafe stop")
	owner := confirmCleanupTestAssignment(t, store, task.TaskID, "generation", state.ClaimCreated)
	if _, err := store.CancelTask(task.TaskID); err != nil {
		t.Fatal(err)
	}
	cleanup := srv.taskCleanup
	attempts := 0
	cleanup.stopOwned = func(context.Context, state.Task, string) (bool, error) {
		attempts++
		if attempts == 1 {
			return false, errors.New("permission denied")
		}
		return true, nil
	}
	cleanup.lockStart = func(taskID string) func() {
		cleanup.lockStart = srv.lockTaskStart
		// Due selection has already happened. Immediate cleanup wins the lock.
		cleanup.finish(t.Context(), taskID)
		return srv.lockTaskStart(taskID)
	}
	if err := cleanup.reconcileDueTaskCleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	cleanup.onTurnEnd(t.Context(), owner.AssignedAgentID, owner.AssignedGeneration, owner.ExecutionTurn)
	unsafe, err := store.ReadTask(task.TaskID)
	if err != nil || attempts != 1 || !unsafe.CleanupUnsafe || !unsafe.PendingRelease || unsafe.CleanupFailureCount != 1 {
		t.Fatalf("unsafe effect retried without repair: attempts=%d row=%+v, %v", attempts, unsafe, err)
	}
	if _, err := store.RepairTaskCleanup(task.TaskID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := cleanup.reconcileDueTaskCleanup(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	settled, err := store.ReadTask(task.TaskID)
	if err != nil || attempts != 2 || settled.PendingRelease || settled.CleanupUnsafe ||
		settled.RuntimeClaim != "" || settled.Outcome != state.OutcomeCancelled {
		t.Fatalf("explicit repair did not settle only the retained effect: attempts=%d row=%+v, %v", attempts, settled, err)
	}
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
	if err := srv.taskCleanup.reconcileDueTaskCleanup(t.Context()); err != nil {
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
	if err := srv.taskCleanup.reconcileDueTaskCleanup(t.Context()); err != nil {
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
	cancelled, err := srv.cancelTask(t.Context(), task.TaskID, nil)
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
		if err := srv.taskCleanup.reconcileDueTaskCleanup(t.Context()); err != nil {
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
