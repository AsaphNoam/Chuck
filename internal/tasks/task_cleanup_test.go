package tasks

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func cleanupStore(t *testing.T) *state.Store {
	t.Helper()
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func newCleanupTask(t *testing.T, store *state.Store, name string) state.Task {
	t.Helper()
	id, err := store.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.CreateTaskWithAttachments(state.Task{
		TaskID: id, Project: "project", DisplayName: name, Instruction: "work",
		TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "human",
	}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	return task
}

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
	if err := cleanup.ReconcileDueTaskCleanup(t.Context()); err != nil {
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
	cleanup.OnTurnEnd(t.Context(), owner.AssignedAgentID, owner.AssignedGeneration, "waiting-turn")
	cleanup.OnTurnEnd(t.Context(), owner.AssignedAgentID, owner.AssignedGeneration, "waiting-turn")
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

// TS-10.R19/R48: even when turn IDs repeat, a callback that found an old
// yield cannot authorize the stop of its successor's active reporting turn.
func TestTaskCleanupFencesTurnEndAcrossReassignment(t *testing.T) {
	store := cleanupStore(t)
	task := newCleanupTask(t, store, "yield then report")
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
	ownerTasks := New(Dependencies{Store: store, Log: slog.New(slog.DiscardHandler), Effects: Effects{
		Publish: func(state.Task) {}, ReconcilePipeline: func(state.Task) {},
	}})
	cleanup := &ownerTasks.taskCleanup
	var interleaved bool
	cleanup.lockStart = func(taskID string) func() {
		unlock := ownerTasks.LockStart(taskID)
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
	cleanup.OnTurnEnd(t.Context(), owner.AssignedAgentID, owner.AssignedGeneration, owner.ExecutionTurn)
	fresh, err := store.ReadTask(task.TaskID)
	if !interleaved || err != nil || !fresh.PendingRelease || fresh.AssignedGeneration != "successor" ||
		fresh.RuntimeClaim != state.ClaimCreated {
		t.Fatalf("successor release was not retained: %+v, %v", fresh, err)
	}
}

// TS-10.R35: a due snapshot taken before permission denial carries no
// authority to retry after it. Explicit repair re-arms the retained effect.
func TestTaskCleanupRereadsUnsafeEligibility(t *testing.T) {
	store := cleanupStore(t)
	task := newCleanupTask(t, store, "unsafe stop")
	owner := confirmCleanupTestAssignment(t, store, task.TaskID, "generation", state.ClaimCreated)
	if _, err := store.CancelTask(task.TaskID); err != nil {
		t.Fatal(err)
	}
	ownerTasks := New(Dependencies{Store: store, Log: slog.New(slog.DiscardHandler), Effects: Effects{
		Publish: func(state.Task) {}, ReconcilePipeline: func(state.Task) {},
	}})
	cleanup := &ownerTasks.taskCleanup
	attempts := 0
	cleanup.stopOwned = func(context.Context, state.Task, string) (bool, error) {
		attempts++
		if attempts == 1 {
			return false, errors.New("permission denied")
		}
		return true, nil
	}
	cleanup.lockStart = func(taskID string) func() {
		cleanup.lockStart = ownerTasks.LockStart
		// Due selection has already happened. Immediate cleanup wins the lock.
		cleanup.Finish(t.Context(), taskID)
		return ownerTasks.LockStart(taskID)
	}
	if err := cleanup.ReconcileDueTaskCleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	cleanup.OnTurnEnd(t.Context(), owner.AssignedAgentID, owner.AssignedGeneration, owner.ExecutionTurn)
	unsafe, err := store.ReadTask(task.TaskID)
	if err != nil || attempts != 1 || !unsafe.CleanupUnsafe || !unsafe.PendingRelease || unsafe.CleanupFailureCount != 1 {
		t.Fatalf("unsafe effect retried without repair: attempts=%d row=%+v, %v", attempts, unsafe, err)
	}
	if _, err := store.RepairTaskCleanup(task.TaskID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := cleanup.ReconcileDueTaskCleanup(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	settled, err := store.ReadTask(task.TaskID)
	if err != nil || attempts != 2 || settled.PendingRelease || settled.CleanupUnsafe ||
		settled.RuntimeClaim != "" || settled.Outcome != state.OutcomeCancelled {
		t.Fatalf("explicit repair did not settle only the retained effect: attempts=%d row=%+v, %v", attempts, settled, err)
	}
}
