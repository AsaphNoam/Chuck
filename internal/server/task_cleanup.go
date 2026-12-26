package server

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// taskCleanup settles release and yield intents through the same path for
// immediate controls, turn end, dispatcher retries and restart recovery.
type taskCleanup struct {
	store *state.Store
	log   *slog.Logger

	lockStart         func(string) func()
	stopOwned         func(context.Context, state.Task, string) (bool, error)
	borrowedSettled   func(agentID, generation, endingTurn string) (bool, error)
	cancelBorrowed    func(context.Context, string, string, string) (bool, error)
	publish           func(state.Task)
	publishRelease    func(state.Task)
	publishYield      func(state.Task)
	reconcilePipeline func(state.Task)

	dueAfter state.TaskCleanupKey // owned by startup recovery, then the task tick
}

type taskCleanupTurn struct {
	agentID, generation, turnID string
}

func deferredTaskCleanup(task state.Task) bool {
	return task.PendingYield || task.OutcomeSource == "agent"
}

func (c *taskCleanup) onTurnEnd(ctx context.Context, agentID, generation, turnID string) {
	c.releaseYieldedTask(ctx, agentID, generation, turnID)
	c.releaseReportedTask(ctx, agentID, generation, turnID)
}

// releaseYieldedTask applies a durable wait only after the wait tool response's
// turn has ended. Created/woke runtimes release capacity through the ordinary
// stop path; borrowed conversations remain running and only release assignment
// execution ownership.
func (c *taskCleanup) releaseYieldedTask(ctx context.Context, agentID, generation, turnID string) {
	task, err := c.store.PendingYieldTask(agentID, generation)
	if errors.Is(err, state.ErrNotFound) {
		return
	}
	if err != nil {
		c.log.Debug("read pending task yield failed", "agent", agentID, "err", err)
		return
	}
	c.finishObserved(ctx, task.TaskID, taskCleanupTurn{agentID, generation, turnID})
}

// releaseReportedTask completes the release a recorded result already promised:
// it stops a runtime this task created or woke and leaves a borrowed one alone,
// then drops the claim (FS-16.R4, TS-10.R19). A stop that cannot happen now
// leaves the durable intent standing for recovery to finish, because dropping
// the claim first would abandon a live runtime nothing owns (INV §15).
func (c *taskCleanup) releaseReportedTask(ctx context.Context, agentID, generation, turnID string) {
	task, err := c.store.PendingReleaseTask(agentID, generation)
	if errors.Is(err, state.ErrNotFound) {
		return
	}
	if err != nil {
		c.log.Debug("read pending task release failed", "agent", agentID, "err", err)
		return
	}
	c.finishObserved(ctx, task.TaskID, taskCleanupTurn{agentID, generation, turnID})
}

// reconcileDueTaskCleanup performs one bounded pass. The caller decides whether failure
// to list due work is fatal (startup) or can wait for the next tick.
func (c *taskCleanup) reconcileDueTaskCleanup(ctx context.Context) error {
	due, err := c.store.DueTaskCleanup(taskDispatchBatch, c.dueAfter)
	if err != nil {
		return err
	}
	for _, key := range due {
		c.dueAfter = key
		c.finish(ctx, key.TaskID)
	}
	if len(due) < taskDispatchBatch {
		c.dueAfter = state.TaskCleanupKey{}
	}
	return nil
}

func (c *taskCleanup) finish(ctx context.Context, taskID string) {
	c.finishObserved(ctx, taskID, taskCleanupTurn{})
}

// Reread the durable intent under the task-start lock before applying it.
// A turn-end observation can grant authority only for its own generation.
func (c *taskCleanup) finishObserved(ctx context.Context, taskID string, observed taskCleanupTurn) {
	unlock := c.lockStart(taskID)
	defer unlock()
	task, err := c.store.ReadTask(taskID)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		c.log.Warn("read task cleanup", "task", taskID, "err", err)
	}
	if err != nil || task.CleanupUnsafe || (!task.PendingRelease && !task.PendingYield) {
		return
	}
	if observed.agentID != "" && (task.AssignedAgentID != observed.agentID || task.AssignedGeneration != observed.generation) {
		return
	}
	// A busy deferral is not a failure backoff: the turn end it waited for
	// may settle the effect at once.
	busyDeferral := observed.turnID != "" && task.CleanupFailureCount == 0
	if task.CleanupNextRetryAt != nil && task.CleanupNextRetryAt.After(time.Now().UTC()) && !busyDeferral {
		return
	}
	phase := "release"
	if task.PendingYield {
		phase = "yield"
	}
	if task.RuntimeClaim == state.ClaimBorrowed && task.Outcome == state.OutcomeCancelled {
		if task.ExecutionTurn == "" {
			c.recordFailure(task, phase, errors.New("missing guarded task turn for borrowed-runtime cancellation"), true)
			return
		}
		cancelCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		_, err := c.cancelBorrowed(cancelCtx, task.AssignedAgentID, task.AssignedGeneration, task.ExecutionTurn)
		cancel()
		if err != nil {
			c.recordFailure(task, phase, err, isUnsafeTaskCleanupError(err))
			return
		}
	}
	settled := true
	switch task.RuntimeClaim {
	case state.ClaimCreated, state.ClaimWoke:
		settled, err = c.stopOwned(ctx, task, observed.turnID)
	case state.ClaimBorrowed:
		if deferredTaskCleanup(task) {
			settled, err = c.borrowedSettled(task.AssignedAgentID, task.AssignedGeneration, observed.turnID)
		}
	}
	if err != nil {
		c.recordFailure(task, phase, err, isUnsafeTaskCleanupError(err))
		return
	}
	if !settled {
		// Turn end or a later retry settles a busy runtime once its turn or
		// lifecycle transition ends. Keep the existing failure streak.
		if err := c.store.DeferTaskCleanup(task.TaskID, time.Now().UTC().Add(taskDispatchInterval)); err != nil {
			c.log.Debug("defer busy task cleanup", "task", task.TaskID, "err", err)
		}
		c.log.Debug("task cleanup waits for runtime quiescence or lifecycle release", "task", task.TaskID, "phase", phase)
		return
	}
	if task.PendingYield {
		settled, err := c.store.CompleteTaskYield(task.TaskID)
		if err != nil {
			c.recordFailure(task, phase, err, isUnsafeTaskCleanupError(err))
			return
		}
		c.publishYield(settled)
		c.reconcilePipeline(task)
		return
	}
	if err := c.store.CompleteTaskRelease(task.TaskID); err != nil {
		c.recordFailure(task, phase, err, isUnsafeTaskCleanupError(err))
		return
	}
	// The release bumped the revision and may have cleared a cleanup attention
	// reason; clients holding the pre-release row refetch it (TS-10.R11).
	c.publishRelease(task)
	c.reconcilePipeline(task)
}

func (c *taskCleanup) recordFailure(task state.Task, phase string, cause error, unsafe bool) {
	effectKey := phase + ":" + task.TaskID + ":" + task.AssignedGeneration
	updated, err := c.store.RecordTaskCleanupFailureClassified(task.TaskID, phase, effectKey, cause, unsafe)
	if err != nil {
		c.log.Warn("record task cleanup failure", "task", task.TaskID, "err", err)
		return
	}
	c.publish(updated)
	c.log.Debug("task cleanup deferred", "task", task.TaskID, "phase", phase, "err", cause)
}

func isUnsafeTaskCleanupError(err error) bool {
	if errors.Is(err, runtime.ErrNoHandle) {
		return true
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "permission denied") || strings.Contains(text, "uncorroborated")
}
