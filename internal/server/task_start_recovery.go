package server

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// taskStartRecovery settles interrupted reservations and retains work that
// startup could not settle. Live admissions never enter its retry queue.
type taskStartRecovery struct {
	store                    *state.Store
	log                      *slog.Logger
	tryLockStart             func(string) (func(), bool)
	reap                     func(context.Context, string) error
	interrupt                func(state.Task, string)
	publishUnsuccessfulStart func(state.Task)

	mu       sync.Mutex
	attempts map[string]string
	order    []string
}

type interruptedStart struct {
	taskID    string
	attemptID string
}

func (r *taskStartRecovery) recover(ctx context.Context, task state.Task) {
	if !r.settle(ctx, task) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, queued := r.attempts[task.TaskID]; queued {
		return
	}
	if r.attempts == nil {
		r.attempts = make(map[string]string)
	}
	r.attempts[task.TaskID] = task.StartAttemptID
	r.order = append(r.order, task.TaskID)
}

func (r *taskStartRecovery) retry(ctx context.Context) {
	r.mu.Lock()
	limit := min(len(r.order), taskDispatchBatch)
	batch := make([]interruptedStart, 0, limit)
	for _, taskID := range r.order[:limit] {
		batch = append(batch, interruptedStart{taskID, r.attempts[taskID]})
	}
	r.mu.Unlock()
	for _, start := range batch {
		r.retryStart(ctx, start)
	}
}

// Take the shared task-start lock before rereading the reservation. A
// superseded attempt cannot authorize reaping a runtime (INV §5, §15).
func (r *taskStartRecovery) retryStart(ctx context.Context, start interruptedStart) {
	unlock, ok := r.tryLockStart(start.taskID)
	if !ok {
		r.finishRetry(start, true)
		return
	}
	defer unlock()
	fresh, err := r.store.ReadTask(start.taskID)
	retain := err != nil && !errors.Is(err, state.ErrNotFound)
	if err == nil && fresh.State == state.TaskStarting && fresh.StartAttemptID == start.attemptID {
		retain = r.settle(ctx, fresh)
	}
	r.finishRetry(start, retain)
}

func (r *taskStartRecovery) finishRetry(start interruptedStart, retain bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.attempts[start.taskID] != start.attemptID {
		return
	}
	i := slices.Index(r.order, start.taskID)
	r.order = slices.Delete(r.order, i, i+1)
	if retain {
		r.order = append(r.order, start.taskID)
	} else {
		delete(r.attempts, start.taskID)
	}
}

// A borrowed conversation stays up. Its interrupted assignment needs human
// attention because recovery cannot tell whether delivery happened. A task
// that owns its runtime retains the reservation until reaping succeeds
// (FS-16.R4/R17, TS-10.R15).
func (r *taskStartRecovery) settle(ctx context.Context, task state.Task) bool {
	if task.RuntimeClaim == state.ClaimBorrowed {
		r.interrupt(task, "the server restarted while this task was starting in an existing conversation")
		return false
	}
	if task.AssignedAgentID != "" {
		if err := r.reap(ctx, task.AssignedAgentID); err != nil {
			r.log.Warn("reap interrupted task runtime failed", "task", task.TaskID, "err", err)
			return true
		}
	}
	failed, ok, err := r.store.FailTaskStart(task.TaskID, task.StartAttemptID,
		"the server restarted during this start attempt")
	if err != nil {
		r.log.Warn("recover start attempt failed", "task", task.TaskID, "err", err)
		return true
	}
	if ok {
		r.publishUnsuccessfulStart(failed)
	}
	return false
}
