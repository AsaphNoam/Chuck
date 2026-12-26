package server

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"testing"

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
