package server

import (
	"context"
	"errors"
	"slices"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// taskStartOutcome is the disposition one live start attempt reached.
type taskStartOutcome int

const (
	startDeferred taskStartOutcome = iota // give the reservation back, no attempt spent
	startFailed                           // spend one bounded attempt
	startParked                           // the target can never start
)

// taskStartSettlement is the exact settlement one admitted attempt is owed.
type taskStartSettlement struct {
	task    state.Task
	outcome taskStartOutcome
	reason  string
	// stopRuntime requires ending the attempt's own runtime first: its starting
	// reservation is the only durable ownership of that runtime.
	stopRuntime bool
}

// maxRefusedSettlements stops new claims while this many settlements wait for
// the store to accept them. Only workers already admitted can exceed it (INV §16).
const maxRefusedSettlements = 32

func (p *taskProgression) startsSaturated() bool {
	p.startMu.Lock()
	defer p.startMu.Unlock()
	return len(p.unsettledStarts) >= maxRefusedSettlements
}

func (p *taskProgression) settleTaskStart(settlement taskStartSettlement) {
	if err := p.writeTaskStart(settlement); err != nil {
		p.log.Warn("settle task start; will retry", "task", settlement.task.TaskID,
			"attempt", settlement.task.StartAttemptID, "reason", settlement.reason, "err", err)
		p.retainTaskStart(settlement)
	}
}

// retainTaskStart keeps a settlement for the task tick. The worker that owned
// the attempt is gone and startup recovery never sees a live one, so dropping
// it would hold the claim and its capacity until restart (INV §18).
func (p *taskProgression) retainTaskStart(settlement taskStartSettlement) {
	p.startMu.Lock()
	defer p.startMu.Unlock()
	p.unsettledStarts = append(p.unsettledStarts, settlement)
}

// writeTaskStart commits one disposition. The store matches the attempt that
// reserved the row, so a superseded settlement changes and publishes nothing.
func (p *taskProgression) writeTaskStart(settlement taskStartSettlement) error {
	taskID, attemptID := settlement.task.TaskID, settlement.task.StartAttemptID
	var settled state.Task
	var ok bool
	var err error
	switch settlement.outcome {
	case startDeferred:
		settled, ok, err = p.store.AbandonTaskStart(taskID, attemptID)
	case startFailed:
		settled, ok, err = p.store.FailTaskStart(taskID, attemptID, settlement.reason)
	case startParked:
		settled, ok, err = p.store.ParkTaskStart(taskID, attemptID, settlement.reason)
	}
	if err != nil || !ok {
		return err
	}
	if settlement.outcome == startDeferred {
		p.publish(settled)
	} else {
		p.publishUnsuccessfulStart(settled)
	}
	return nil
}

// retryTaskStarts makes one bounded pass over retained settlements. Failures go
// behind unvisited ones so a lasting refusal cannot starve the rest.
func (p *taskProgression) retryTaskStarts(ctx context.Context) {
	p.startMu.Lock()
	n := min(len(p.unsettledStarts), taskDispatchBatch)
	batch := slices.Clone(p.unsettledStarts[:n])
	p.unsettledStarts = slices.Delete(p.unsettledStarts, 0, n)
	p.startMu.Unlock()
	for _, settlement := range batch {
		if ctx.Err() != nil || !p.retryTaskStart(ctx, settlement) {
			p.retainTaskStart(settlement)
		}
	}
}

// retryTaskStart reports whether the settlement is no longer owed. It takes the
// lock cancellation and starts share, so neither can move the row underneath it.
func (p *taskProgression) retryTaskStart(ctx context.Context, settlement taskStartSettlement) bool {
	task := settlement.task
	unlock, ok := p.tryLockStart(task.TaskID)
	if !ok {
		return false
	}
	defer unlock()
	if settlement.stopRuntime {
		fresh, err := p.store.ReadTask(task.TaskID)
		if errors.Is(err, state.ErrNotFound) {
			return true
		}
		if err != nil {
			p.log.Warn("read retained task start", "task", task.TaskID, "err", err)
			return false
		}
		if fresh.State != state.TaskStarting || fresh.StartAttemptID != task.StartAttemptID {
			return true
		}
		if stopped, err := p.stopOwned(ctx, fresh, ""); err != nil || !stopped {
			if err != nil {
				p.log.Warn("stop failed task runtime", "task", task.TaskID, "agent", fresh.AssignedAgentID, "err", err)
			}
			return false
		}
	}
	if err := p.writeTaskStart(settlement); err != nil {
		p.log.Warn("retry task start settlement", "task", task.TaskID, "attempt", task.StartAttemptID, "err", err)
		return false
	}
	return true
}
