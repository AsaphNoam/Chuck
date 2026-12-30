package tasks

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// taskExit is one runtime exit. The generation keeps a retry from interrupting
// work assigned to the runtime that replaced this one.
type taskExit struct {
	agentID, generation, cause string
}

// taskExits retains live exits whose interruption did not commit. The runtime
// reports an exit once and startup recovery never sees a live one, so dropping
// it would hold the claim and its capacity until restart (INV §18/§23).
type taskExits struct {
	exitMu  sync.Mutex
	unsaved []taskExit
}

func (e *taskExits) retain(exit taskExit) {
	e.exitMu.Lock()
	defer e.exitMu.Unlock()
	if !slices.Contains(e.unsaved, exit) {
		e.unsaved = append(e.unsaved, exit)
	}
}

// retryTaskExits makes one bounded pass over retained exits. Failures go behind
// unvisited ones so a lasting refusal cannot starve the rest.
func (s *Owner) retryTaskExits(ctx context.Context) {
	s.taskExits.exitMu.Lock()
	n := min(len(s.unsaved), DispatchBatch)
	batch := slices.Clone(s.unsaved[:n])
	s.unsaved = slices.Delete(s.unsaved, 0, n)
	s.taskExits.exitMu.Unlock()
	for _, exit := range batch {
		if ctx.Err() != nil {
			s.taskExits.retain(exit)
			continue
		}
		if err := s.settleTaskExit(exit); err != nil {
			s.log.Warn("retry task interruption on agent exit", "agent_id", exit.agentID, "err", err)
			s.taskExits.retain(exit)
		}
	}
}

// settleTaskExit commits the interruption this exit owes and then publishes it.
// An error means nothing committed. An unreadable assignment or quota hold is
// an error, because the interruption could destroy a held continuation.
func (s *Owner) settleTaskExit(exit taskExit) error {
	task, err := s.store.AssignedTask(exit.agentID)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return err
	}
	if err == nil && task.AssignedGeneration == exit.generation {
		held, err := s.store.QuotaHoldsTask(task)
		if err != nil {
			return err
		}
		if held {
			return nil
		}
	}
	recoveryKind := "unexpected_exit"
	if exit.cause == "requested_stop" {
		recoveryKind = "interrupted"
	}
	taskID, ok, err := s.store.InterruptTaskForAgent(exit.agentID, exit.generation,
		"the assigned agent went away before recording a result: "+exit.cause, recoveryKind)
	if err != nil || !ok {
		return err
	}
	if interrupted, err := s.store.ReadTask(taskID); err != nil {
		s.log.Warn("read committed interruption", "task", taskID, "err", err)
	} else {
		s.effects.Publish(interrupted)
	}
	s.NotifyTaskWaiters(taskID)
	if s.effects.HasPipeline() && exit.cause == "requested_stop" {
		// A person stopped this owner: recovery never restarts stopped work.
		s.effects.PauseInterruptedOwner(taskID, "interrupted")
	} else {
		s.effects.RecoverStage(taskID, "interrupted", false)
	}
	s.log.Info("task interrupted by agent exit", "agent_id", exit.agentID, "cause", exit.cause)
	return nil
}
