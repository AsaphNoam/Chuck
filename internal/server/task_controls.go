package server

import (
	"context"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// cancelTask runs agent authorization under the same lock as the cancellation
// commit. The operator route already checks its access and stage restrictions.
func (s *Server) cancelTask(cleanupCtx context.Context, taskID string, authorizeAgent func() error) (state.Task, error) {
	unlock := s.lockTaskStart(taskID)
	if authorizeAgent != nil {
		if err := authorizeAgent(); err != nil {
			unlock()
			return state.Task{}, err
		}
	}
	task, err := s.stateStore.CancelTask(taskID)
	unlock()
	if err != nil {
		return state.Task{}, err
	}

	// A cancel has no reporting turn to wait for. Cleanup takes its own
	// task-start lock after the cancellation and release intent commit (TS-10.R19).
	s.finishInterruptedRelease(cleanupCtx, task)
	s.evaluateTaskResult(task.TaskID)
	s.publishTaskUpdate(task)
	return s.rereadTask(task), nil
}
