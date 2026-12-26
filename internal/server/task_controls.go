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
	s.taskCleanup.finish(cleanupCtx, task.TaskID, "")
	s.taskProgress.evaluateTaskResult(task.TaskID)
	s.publishTaskUpdate(task)
	return s.rereadTask(task), nil
}

type retryAssigneeError string

func (e retryAssigneeError) Error() string { return string(e) }

// retryTask takes the task already read through the caller's authority.
func (s *Server) retryTask(existing state.Task) (state.Task, error) {
	// Retry keeps the confirmed assignee. An unavailable assignee is a typed
	// refusal before spending any start attempts (FS-16.R23).
	target := existing.AssignedAgentID
	if target == "" {
		target = existing.TargetAgentID
	}
	if target != "" {
		agent, err := s.stateStore.ReadAgent(target)
		if err != nil {
			return state.Task{}, retryAssigneeError("the agent this task was assigned to no longer exists")
		}
		if agent.Archived {
			return state.Task{}, retryAssigneeError("the agent this task was assigned to is archived")
		}
	}
	task, err := s.stateStore.RetryTask(existing.TaskID)
	if err != nil {
		return state.Task{}, err
	}
	s.publishTaskUpdate(task)
	return task, nil
}

func (s *Server) rearmTask(taskID string, arms []state.TaskArm) (state.Task, error) {
	task, err := s.stateStore.RearmTask(taskID, arms)
	if err != nil {
		return state.Task{}, err
	}
	s.publishTaskUpdate(task)
	return task, nil
}
