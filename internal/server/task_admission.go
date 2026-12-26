package server

import (
	"context"
	"log/slog"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// taskAdmission owns the scan and asynchronous starts in one process. The
// store remains authoritative for readiness, assignment claims and capacity.
type taskAdmission struct {
	store   *state.Store
	log     *slog.Logger
	budget  func() int
	plan    func(state.Task) (state.TaskReservation, bool)
	admit   func(string, state.TaskReservation) (state.Task, bool, bool, error)
	publish func(state.Task)
	start   func(context.Context, state.Task)
	abandon func(state.Task) // returns a reservation no worker will start
	// saturated reports that too many refused settlements already wait.
	saturated func() bool

	mu              sync.Mutex
	after           state.ReadyTaskCursor
	capacityBlocked bool
	slots           chan struct{}  // caps workers across batches, including borrowed starts
	workers         sync.WaitGroup // drains admitted effects before the store can close
}

// stop runs server lifetime cancellation between admission batches. A queued
// pass then sees cancellation before it can reserve anything (TS-10.R17).
func (a *taskAdmission) stop(cancel context.CancelFunc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cancel()
}

// dispatchReady admits ready work in the order it became ready, up to the
// budget. Admission is serial and the effect is not: the admitting statement is
// one fast write whose order is the promise (FS-16.R7), while a launch takes
// seconds and must not hold the pass behind it. ctx must outlive those launches.
func (a *taskAdmission) dispatchReady(ctx context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	// Checked under the lock stop takes, so it holds for the whole pass.
	if ctx.Err() != nil {
		return
	}
	capacityBlocked := a.capacityBlocked
	if capacityBlocked {
		free, err := a.store.TaskRuntimeCapacityFree(a.budget())
		if err != nil {
			a.log.Debug("task dispatch read runtime capacity failed", "err", err)
			return
		}
		if free {
			// Older work was passed over while capacity was full. Start there
			// when a runtime slot opens instead of admitting from the tail.
			a.after = state.ReadyTaskCursor{}
			a.capacityBlocked = false
			capacityBlocked = false
		}
	}
	ready, err := a.store.ReadyTasksAfter(taskDispatchBatch, a.after)
	if err != nil {
		a.log.Debug("task dispatch list ready failed", "err", err)
		return
	}
	// An admission is provisional. Even a whole page of admitted starts
	// can defer back to ready while one borrowed chat is busy.
	for i, row := range ready {
		if row.Err != nil {
			a.log.Warn("skip unreadable ready task", "err", row.Err)
			continue
		}
		if a.saturated() {
			a.log.Warn("task admission paused; the store is refusing start settlements")
			return
		}
		task := row.Task
		plan, ok := a.plan(task)
		if !ok || (capacityBlocked && plan.Claim != state.ClaimBorrowed) {
			continue
		}
		// Take the worker slot before admitting, so a full worker pool leaves the
		// task untouched and still ready rather than starting-with-nobody-working.
		select {
		case a.slots <- struct{}{}:
		default:
			if i > 0 {
				a.after = ready[i-1].Cursor
			}
			a.capacityBlocked = capacityBlocked
			return
		}
		admitted, ok, full, err := a.admit(task.TaskID, plan)
		capacityBlocked = capacityBlocked || full
		if err != nil {
			a.log.Warn("task admission failed", "task", task.TaskID, "err", err)
			// The reservation may have committed before its read-back failed.
			// This attempt will never start, so give it back; the attempt id
			// makes that a no-op when nothing was reserved.
			a.abandon(state.Task{TaskID: task.TaskID, StartAttemptID: plan.AttemptID})
		}
		if err != nil || !ok {
			// Not admitted: no capacity, another task holds this agent, or the row
			// is no longer ready. None of those spends an attempt (FS-16.R25).
			<-a.slots
			continue
		}
		a.publish(admitted)
		a.workers.Go(func() {
			defer func() { <-a.slots }()
			a.start(ctx, admitted)
		})
	}
	if len(ready) < taskDispatchBatch {
		a.after = state.ReadyTaskCursor{}
		a.capacityBlocked = false
	} else {
		a.after = ready[len(ready)-1].Cursor
		a.capacityBlocked = capacityBlocked
	}
}
