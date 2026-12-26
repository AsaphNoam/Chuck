package server

import (
	"log/slog"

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

	parkedTaskAfter string // owned by the task tick
}

// parkTaskStart stops a task whose target can never become startable, spending no
// attempt, because retrying it is not a repair (FS-16.R8, R19).
func (p *taskProgression) parkTaskStart(task state.Task, reason string) {
	if parked, ok, err := p.store.ParkTaskStart(task.TaskID, task.StartAttemptID, reason); err != nil {
		p.log.Debug("park task start failed", "task", task.TaskID, "err", err)
	} else if ok {
		p.publishUnsuccessfulStart(parked)
	}
}

// deferTaskStart gives an admitted reservation back without spending an attempt:
// contention is not a failed start (FS-16.R25).
func (p *taskProgression) deferTaskStart(task state.Task, why string) {
	if deferred, ok, err := p.store.AbandonTaskStart(task.TaskID, task.StartAttemptID); err != nil {
		p.log.Debug("abandon task start failed", "task", task.TaskID, "why", why, "err", err)
	} else if ok {
		p.publish(deferred)
	}
}

// failTaskStart spends one of the bounded attempts and parks the task on the
// last one, so a start that keeps failing surfaces instead of retrying forever
// (FS-16.R8, R25, INV §8).
func (p *taskProgression) failTaskStart(task state.Task, reason string) {
	if failed, ok, err := p.store.FailTaskStart(task.TaskID, task.StartAttemptID, reason); err != nil {
		p.log.Debug("fail task start failed", "task", task.TaskID, "err", err)
	} else if ok {
		p.publishUnsuccessfulStart(failed)
	}
}

// publishUnsuccessfulStart follows a committed park or failed attempt from
// either live dispatch or recovery. Only a dependency failure propagates.
func (p *taskProgression) publishUnsuccessfulStart(task state.Task) {
	p.publish(task)
	p.recoverParkedStage(task)
	p.propagateTaskFailure(task)
}

// evaluateTaskResult releases the arms waiting on a task that just recorded its
// outcome. Evaluation reads the durable registration rather than an outcome
// handed to it, so a dropped or repeated notification changes nothing
// (TS-10.R3).
func (p *taskProgression) evaluateTaskResult(taskID string) {
	p.evaluateSourceResult(state.SourceTask, taskID)
	p.notifyTaskWaiters(taskID)
}

// notifyTaskWaiters is the fast path for every actionable watched change — a
// result, an interruption, a park or a deletion (FS-16.R33, TS-10.R27). It is
// only a hint: reconcileTaskWaits rediscovers anything it drops (TS-10.R49).
func (p *taskProgression) notifyTaskWaiters(taskID string) {
	changed, err := p.store.NotifyTaskWaiters(taskID)
	if err != nil {
		p.log.Debug("notify task waiters failed", "task", taskID, "err", err)
		return
	}
	p.publishWokenWaiters(changed)
}

// reconcileTaskWaits wakes a bounded batch of waiters whose saved watches
// already name actionable work, so a crash or a lost hint never strands one.
func (p *taskProgression) reconcileTaskWaits() {
	changed, err := p.store.ReconcileTaskWaits(taskDispatchBatch)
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

func (p *taskProgression) evaluateSourceResult(sourceKind, sourceID string) {
	if changed, err := p.store.EvaluateSource(sourceKind, sourceID); err != nil {
		p.log.Debug("evaluate work result failed", "source_kind", sourceKind, "source_id", sourceID, "err", err)
	} else {
		for _, task := range changed {
			p.publish(task)
			p.propagateTaskFailure(task)
		}
	}
}

func (p *taskProgression) reconcileParkedTaskSources() {
	ids, err := p.store.ParkedTaskSourcesAfter(p.parkedTaskAfter, taskDispatchBatch)
	if err != nil {
		p.log.Warn("list parked prerequisites", "err", err)
		return
	}
	for _, id := range ids {
		p.parkedTaskAfter = id
		p.evaluateSourceResult(state.SourceTask, id)
	}
	if len(ids) < taskDispatchBatch {
		p.parkedTaskAfter = ""
	}
}

func (p *taskProgression) propagateTaskFailure(task state.Task) {
	if task.State != state.TaskDependencyFailed {
		return
	}
	changed, err := p.store.MarkSourceUnsatisfiable(state.SourceTask, task.TaskID)
	if err != nil {
		p.log.Debug("propagate task failure", "task", task.TaskID, "err", err)
		return
	}
	for _, dependent := range changed {
		p.publish(dependent)
		p.propagateTaskFailure(dependent)
	}
	p.notifyTaskWaiters(task.TaskID)
}
