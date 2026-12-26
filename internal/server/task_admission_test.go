package server

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// A full runtime budget must let the scan reach borrowed work. Once capacity
// frees, the next charged reservation must come from the head of the queue.
func TestReadyAdmissionReturnsToOldestAfterCapacityFrees(t *testing.T) {
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	create := func(id string) state.Task {
		t.Helper()
		task, err := store.CreateTaskWithAttachments(state.Task{
			TaskID: id, Project: "project", DisplayName: id, Instruction: "work",
			TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "human",
		}, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	const budget = 1
	holder := create("tk_holder")
	_, ok, _, err := store.AdmitReadyTask(holder.TaskID, state.TaskReservation{
		AttemptID: "ta_holder", AgentID: "a_holder", Generation: "ta_holder", Claim: state.ClaimCreated,
	}, budget)
	if err != nil || !ok {
		t.Fatalf("reserve holder: ok=%v, err=%v", ok, err)
	}
	oldest := create("tk_oldest")
	for i := 1; i < taskDispatchBatch; i++ {
		create(fmt.Sprintf("tk_first_page_%d", i))
	}
	borrowed := create("tk_borrowed")
	for i := 1; i < taskDispatchBatch; i++ {
		create(fmt.Sprintf("tk_second_page_%d", i))
	}
	youngest := create("tk_youngest")

	var published []string
	releaseBorrowed := make(chan struct{})
	admission := taskAdmission{
		saturated: func() bool { return false },
		store:     store,
		log:       slog.New(slog.DiscardHandler),
		budget: func() int {
			return budget
		},
		plan: func(task state.Task) (state.TaskReservation, bool) {
			claim := state.ClaimCreated
			if task.TaskID == borrowed.TaskID {
				claim = state.ClaimBorrowed
			}
			return state.TaskReservation{
				AttemptID: "ta_" + task.TaskID, AgentID: "a_" + task.TaskID,
				Generation: "g_" + task.TaskID, Claim: claim,
			}, true
		},
		admit: func(id string, plan state.TaskReservation) (state.Task, bool, bool, error) {
			return store.AdmitReadyTask(id, plan, budget)
		},
		publish: func(task state.Task) {
			published = append(published, task.TaskID)
			row, err := store.ReadTask(task.TaskID)
			if err != nil || row.State != state.TaskStarting || row.StartAttemptID != task.StartAttemptID {
				t.Fatalf("publication without matching durable reservation: %+v, err=%v", row, err)
			}
		},
		start: func(ctx context.Context, task state.Task) {
			if task.TaskID == borrowed.TaskID {
				select {
				case <-releaseBorrowed:
				case <-ctx.Done():
				}
			}
		},
		slots: make(chan struct{}, 1),
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() {
		cancel()
		admission.workers.Wait()
	})
	assertReady := func(task state.Task) {
		t.Helper()
		row, err := store.ReadTask(task.TaskID)
		if err != nil || row.State != state.TaskReady || row.Revision != task.Revision || row.StartAttemptCount != 0 {
			t.Fatalf("%s changed before admission: %+v, err=%v", task.TaskID, row, err)
		}
	}
	admission.dispatchReady(ctx)
	if len(published) != 0 {
		t.Fatalf("published with a full runtime budget: %v", published)
	}
	admission.dispatchReady(ctx)
	if len(published) != 1 || published[0] != borrowed.TaskID {
		t.Fatalf("published %v, want only the borrowed task on the second page", published)
	}
	if _, err := store.CancelTask(holder.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteTaskRelease(holder.TaskID); err != nil {
		t.Fatal(err)
	}
	admission.dispatchReady(ctx)
	assertReady(oldest)
	assertReady(youngest)
	close(releaseBorrowed)
	admission.workers.Wait()

	admission.dispatchReady(ctx)
	if len(published) != 2 || published[1] != oldest.TaskID {
		t.Fatalf("published %v, want the oldest charged task once capacity frees", published)
	}
	assertReady(youngest)
}
