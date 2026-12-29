package tasks

import (
	"context"
	"log/slog"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// taskProgression applies the durable decisions that feed work back into task
// dispatch. The server supplies post-commit effects and still owns the tick,
// attempt claims, assignment delivery and exact-runtime cleanup.
type taskProgression struct {
	store *state.Store
	log   *slog.Logger

	publish            func(state.Task)
	recoverParkedStage func(state.Task)
	dispatchCommitted  func()

	tryLockStart func(string) (func(), bool)
	stopOwned    func(context.Context, state.Task, string) (bool, error)

	parkedTaskAfter string // owned by the task tick
	startMu         sync.Mutex
	unsettledStarts []taskStartSettlement
}

// ParkTaskStart stops a task whose target can never become startable, spending no
// attempt, because retrying it is not a repair (FS-16.R8, R19).
func (p *taskProgression) ParkTaskStart(task state.Task, reason string) {
	p.settleTaskStart(taskStartSettlement{task: task, outcome: startParked, reason: reason})
}

// deferTaskStart gives an admitted reservation back without spending an attempt:
// contention is not a failed start (FS-16.R25).
func (p *taskProgression) deferTaskStart(task state.Task, why string) {
	p.settleTaskStart(taskStartSettlement{task: task, outcome: startDeferred, reason: why})
}

// FailTaskStart spends one of the bounded attempts and parks the task on the
// last one, so a start that keeps failing surfaces instead of retrying forever
// (FS-16.R8, R25, INV §8).
func (p *taskProgression) FailTaskStart(task state.Task, reason string) {
	p.settleTaskStart(taskStartSettlement{task: task, outcome: startFailed, reason: reason})
}

// publishUnsuccessfulStart follows a committed park or failed attempt from
// either live dispatch or recovery. Only a dependency failure propagates.
func (p *taskProgression) publishUnsuccessfulStart(task state.Task) {
	p.publish(task)
	p.PropagateTaskFailure(task)
	// Stage recovery may convert the park into an interruption. Evaluate
	// its dependents while the park can still be read as a durable fact.
	p.recoverParkedStage(task)
}

// EvaluateTaskResult releases the arms waiting on a task that just recorded its
// outcome. Evaluation reads the durable registration rather than an outcome
// handed to it, so a dropped or repeated notification changes nothing
// (TS-10.R3).
func (p *taskProgression) EvaluateTaskResult(taskID string) {
	p.EvaluateSourceResult(state.SourceTask, taskID)
	p.NotifyTaskWaiters(taskID)
}

// NotifyTaskWaiters is the fast path for every actionable watched change — a
// result, an interruption, a park or a deletion (FS-16.R33, TS-10.R27). It is
// only a hint: ReconcileTaskWaits rediscovers anything it drops (TS-10.R49).
func (p *taskProgression) NotifyTaskWaiters(taskID string) {
	changed, err := p.store.NotifyTaskWaiters(taskID)
	if err != nil {
		p.log.Debug("notify task waiters failed", "task", taskID, "err", err)
		return
	}
	p.publishWokenWaiters(changed)
}

// ReconcileTaskWaits wakes a bounded batch of waiters whose saved watches
// already name actionable work, so a crash or a lost hint never strands one.
func (p *taskProgression) ReconcileTaskWaits() {
	changed, err := p.store.ReconcileTaskWaits(DispatchBatch)
	if err != nil {
		p.log.Debug("reconcile task waits failed", "err", err)
		return
	}
	p.publishWokenWaiters(changed)
}

func (p *taskProgression) publishWokenWaiters(changed []state.Task) {
	for _, task := range changed {
		p.publishAndDispatchReady(task)
	}
}

// publishAndDispatchReady is shared by wait notification and successful yield
// cleanup. The durable row says when a waiter can compete for admission.
func (p *taskProgression) publishAndDispatchReady(task state.Task) {
	p.publish(task)
	if task.State == state.TaskReady {
		go p.dispatchCommitted()
	}
}

func (p *taskProgression) EvaluateSourceResult(sourceKind, sourceID string) {
	if changed, err := p.store.EvaluateSource(sourceKind, sourceID); err != nil {
		p.log.Debug("evaluate work result failed", "source_kind", sourceKind, "source_id", sourceID, "err", err)
	} else {
		for _, task := range changed {
			p.publish(task)
			p.PropagateTaskFailure(task)
		}
	}
}

func (p *taskProgression) ReconcileParkedTaskSources() {
	ids, err := p.store.ParkedTaskSourcesAfter(p.parkedTaskAfter, DispatchBatch)
	if err != nil {
		p.log.Warn("list parked prerequisites", "err", err)
		return
	}
	for _, id := range ids {
		p.parkedTaskAfter = id
		p.EvaluateSourceResult(state.SourceTask, id)
	}
	if len(ids) < DispatchBatch {
		p.parkedTaskAfter = ""
	}
}

func (p *taskProgression) PropagateTaskFailure(task state.Task) {
	if task.State != state.TaskDependencyFailed {
		return
	}
	// The publication can outlive Retry or Re-arm. Re-evaluate the durable
	// source through the same path as the missed-hint sweep.
	p.EvaluateTaskResult(task.TaskID)
}
