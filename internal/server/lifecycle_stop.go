package server

import (
	"context"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// stopExecutionClaimed settles an execution-specific stop under the lifecycle
// claim. After restart, the durable generation must match before orphan proof
// can authorize stopping a process.
func (s *Server) stopExecutionClaimed(ctx context.Context, agentID, generation string, idleOnly bool, endingTurn string) (bool, error) {
	current := s.registry.Generation(agentID)
	if current == "" {
		running, err := s.stateStore.ReadRunning(agentID)
		if errors.Is(err, state.ErrNotFound) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if running.Generation != generation {
			return true, nil
		}
		return true, s.stopRuntimeClaimed(ctx, agentID)
	}
	if current != generation {
		return true, nil
	}
	if !idleOnly {
		// A person-recorded result or cancel stops its own generation
		// immediately; it has no turn to wait for (R19).
		return true, s.stopRuntimeClaimed(ctx, agentID)
	}
	stopped, err := s.registry.StopGuardedIdle(ctx, agentID, generation, endingTurn)
	return stopped && err == nil, err
}

// stopRuntimeClaimed performs the stop + teardown. The caller must already hold the
// lifecycle claim for the agent.
func (s *Server) stopRuntimeClaimed(ctx context.Context, agentID string) error {
	if err := s.registry.Stop(ctx, agentID); err != nil {
		if !errors.Is(err, runtime.ErrNoHandle) {
			return err
		}
		if err := s.reapOrphanRuntime(agentID); err != nil {
			return err
		}
	}
	s.teardownAgentRegistration(agentID, "")
	return runtime.RetryQuestionRetirement(s.stateStore, agentID)
}
