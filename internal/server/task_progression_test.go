package server

import (
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// A parked prerequisite whose notification was lost must still park its
// transitive dependents and make a yielded watcher eligible for admission.
func TestTaskProgressionRecoversMissedDependencyFailure(t *testing.T) {
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	create := func(id, source string) state.Task {
		t.Helper()
		task := state.Task{TaskID: id, Project: "project", DisplayName: id, Instruction: "work",
			TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "person"}
		if source != "" {
			task.CreatedByKind, task.CreatedByAgentID = "agent", "a_watcher"
			task.Arms = []state.TaskArm{{Kind: state.ArmWorkResult, SourceKind: state.SourceTask,
				SourceID: source, SatisfyingOutcomes: []string{state.OutcomeSuccess}}}
		}
		saved, err := store.CreateTaskWithAttachments(task, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	root := create("tk_root", "")
	child := create("tk_child", root.TaskID)
	leaf := create("tk_leaf", child.TaskID)
	watcher := create("tk_watcher", "")
	if _, err := store.DB().Exec(`UPDATE tasks SET state=?, assigned_agent_id='a_watcher',
assigned_generation='g_watcher', runtime_claim=?, execution_handle='exec_watcher' WHERE task_id=?`,
		state.TaskRunning, state.ClaimBorrowed, watcher.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.WaitForTasks("a_watcher", "g_watcher", "exec_watcher",
		[]state.TaskWaitObservation{{TaskID: leaf.TaskID, AfterRevision: leaf.Revision}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CompleteTaskYield(watcher.TaskID); err != nil {
		t.Fatal(err)
	}
	attempt := state.TaskReservation{AgentID: "a_root", Generation: "g_root", AttemptID: "attempt_root", Claim: state.ClaimCreated}
	if _, ok, _, err := store.AdmitReadyTask(root.TaskID, attempt, 10); err != nil || !ok {
		t.Fatalf("admit root: ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.ParkTaskStart(root.TaskID, attempt.AttemptID, "invalid configuration"); err != nil || !ok {
		t.Fatalf("park root without a notification: ok=%v err=%v", ok, err)
	}

	var published []string
	dispatched := make(chan struct{}, 1)
	progress := taskProgression{
		store: store,
		log:   slog.New(slog.DiscardHandler),
		publish: func(task state.Task) {
			published = append(published, task.TaskID)
		},
		dispatchCommitted: func() { dispatched <- struct{}{} },
	}
	progress.reconcileParkedTaskSources()
	wantPublished := []string{child.TaskID, leaf.TaskID, watcher.TaskID}
	if !slices.Equal(published, wantPublished) {
		t.Fatalf("published %v, want %v from the parked-source pass", published, wantPublished)
	}
	progress.reconcileTaskWaits()
	progress.reconcileParkedTaskSources()
	if !slices.Equal(published, wantPublished) {
		t.Fatalf("replay published additional updates: %v", published)
	}
	select {
	case <-dispatched:
	case <-time.After(time.Second):
		t.Fatal("ready watcher did not request dispatch")
	}
	for _, id := range []string{child.TaskID, leaf.TaskID} {
		task, err := store.ReadTask(id)
		if err != nil || task.State != state.TaskDependencyFailed {
			t.Fatalf("dependent %s = %s, err=%v", id, task.State, err)
		}
	}
	resumed, err := store.ReadTask(watcher.TaskID)
	if err != nil || resumed.State != state.TaskReady || !resumed.ContinuationPending ||
		resumed.AssignedAgentID != "a_watcher" || resumed.WaitVersion != 1 {
		t.Fatalf("watcher did not retain its continuation: %+v, err=%v", resumed, err)
	}
}
