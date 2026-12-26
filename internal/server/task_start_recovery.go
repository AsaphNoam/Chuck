package server

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// taskStartRecovery settles reservations and assignments interrupted by a
// restart. Live admissions never enter its retry queue.
type taskStartRecovery struct {
	store                    *state.Store
	log                      *slog.Logger
	tryLockStart             func(string) (func(), bool)
	reap                     func(ctx context.Context, agentID, generation string) error
	publishInterruption      func(string)
	publishUnsuccessfulStart func(state.Task)

	mu       sync.Mutex
	attempts map[string]startupAssignment
	order    []string
}

type startupAssignment struct {
	taskID, state, attemptID, executionHandle string
	agentID, generation, claim                string
}

func startupAssignmentOf(task state.Task) startupAssignment {
	return startupAssignment{
		taskID: task.TaskID, state: task.State, attemptID: task.StartAttemptID,
		executionHandle: task.ExecutionHandle, agentID: task.AssignedAgentID,
		generation: task.AssignedGeneration, claim: task.RuntimeClaim,
	}
}

func (r *taskStartRecovery) recover(ctx context.Context, task state.Task) {
	retain, interrupted := r.settle(ctx, task)
	if interrupted {
		r.publishInterruption(task.TaskID)
	}
	if !retain {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, queued := r.attempts[task.TaskID]; queued {
		return
	}
	if r.attempts == nil {
		r.attempts = make(map[string]startupAssignment)
	}
	r.attempts[task.TaskID] = startupAssignmentOf(task)
	r.order = append(r.order, task.TaskID)
}

func (r *taskStartRecovery) retry(ctx context.Context) {
	r.mu.Lock()
	limit := min(len(r.order), taskDispatchBatch)
	batch := make([]startupAssignment, 0, limit)
	for _, taskID := range r.order[:limit] {
		batch = append(batch, r.attempts[taskID])
	}
	r.mu.Unlock()
	for _, start := range batch {
		r.retryAssignment(ctx, start)
	}
}

// Take the shared task-start lock before rereading the reservation. A
// superseded attempt cannot authorize reaping a runtime (INV §5, §15).
func (r *taskStartRecovery) retryAssignment(ctx context.Context, start startupAssignment) {
	unlock, ok := r.tryLockStart(start.taskID)
	if !ok {
		r.finishRetry(start, true)
		return
	}
	fresh, err := r.store.ReadTask(start.taskID)
	retain := err != nil && !errors.Is(err, state.ErrNotFound)
	if retain {
		r.log.Warn("read startup task assignment for retry", "task", start.taskID, "err", err)
	}
	var interrupted bool
	if err == nil && startupAssignmentOf(fresh) == start && !fresh.PendingRelease && !fresh.PendingYield {
		retain, interrupted = r.settle(ctx, fresh)
	}
	r.finishRetry(start, retain)
	unlock()
	if interrupted {
		r.publishInterruption(start.taskID)
	}
}

func (r *taskStartRecovery) finishRetry(start startupAssignment, retain bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.attempts[start.taskID] != start {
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
// that owns its runtime retains the reservation until reaping succeeds. Only
// the generation it reserved is its own: a person can resume the conversation
// between retries (FS-16.R4/R17, TS-10.R15, INV §23).
func (r *taskStartRecovery) settle(ctx context.Context, task state.Task) (retain, interrupted bool) {
	if task.State == state.TaskRunning || task.RuntimeClaim == state.ClaimBorrowed {
		reason := "the server restarted while this task was running"
		if task.State == state.TaskStarting {
			reason = "the server restarted while this task was starting in an existing conversation"
		}
		committed, err := r.store.InterruptTaskAtRestart(task, reason)
		if err != nil {
			r.log.Warn("interrupt task at restart failed", "task", task.TaskID, "err", err)
		}
		return err != nil, committed
	}
	if task.AssignedAgentID != "" {
		if err := r.reap(ctx, task.AssignedAgentID, task.AssignedGeneration); err != nil {
			r.log.Warn("reap interrupted task runtime failed", "task", task.TaskID, "err", err)
			return true, false
		}
	}
	failed, ok, err := r.store.FailTaskStart(task.TaskID, task.StartAttemptID,
		"the server restarted during this start attempt")
	if err != nil {
		r.log.Warn("recover start attempt failed", "task", task.TaskID, "err", err)
		return true, false
	}
	if ok {
		r.publishUnsuccessfulStart(failed)
	}
	return false, false
}
