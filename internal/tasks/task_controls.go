package tasks

import (
	"context"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// CancelTask runs agent authorization under the same lock as the cancellation
// commit. The operator route already checks its access and stage restrictions.
func (s *Owner) CancelTask(cleanupCtx context.Context, taskID string, authorizeAgent func() error) (state.Task, error) {
	unlock := s.LockStart(taskID)
	if authorizeAgent != nil {
		if err := authorizeAgent(); err != nil {
			unlock()
			return state.Task{}, err
		}
	}
	task, err := s.store.CancelTask(taskID)
	unlock()
	if err != nil {
		return state.Task{}, err
	}

	// A cancel has no reporting turn to wait for. Cleanup takes its own
	// task-start lock after the cancellation and release intent commit (TS-10.R19).
	s.Finish(cleanupCtx, task.TaskID)
	s.EvaluateTaskResult(task.TaskID)
	s.effects.Publish(task)
	return s.Reread(task), nil
}

type RetryAssigneeError string

func (e RetryAssigneeError) Error() string { return string(e) }

// RetryTask takes the task already read through the caller's authority.
func (s *Owner) RetryTask(existing state.Task) (state.Task, error) {
	// Retry keeps the confirmed assignee. An unavailable assignee is a typed
	// refusal before spending any start attempts (FS-16.R23).
	target := existing.AssignedAgentID
	if target == "" {
		target = existing.TargetAgentID
	}
	if target != "" {
		agent, err := s.store.ReadAgent(target)
		if err != nil {
			return state.Task{}, RetryAssigneeError("the agent this task was assigned to no longer exists")
		}
		if agent.Archived {
			return state.Task{}, RetryAssigneeError("the agent this task was assigned to is archived")
		}
	}
	task, err := s.store.RetryTask(existing.TaskID)
	if err != nil {
		return state.Task{}, err
	}
	s.effects.Publish(task)
	return task, nil
}

func (s *Owner) RearmTask(taskID string, arms []state.TaskArm) (state.Task, error) {
	task, err := s.store.RearmTask(taskID, arms)
	if err != nil {
		return state.Task{}, err
	}
	s.effects.Publish(task)
	return task, nil
}
