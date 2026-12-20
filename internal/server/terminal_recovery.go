package server

import (
	"errors"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func (s *Server) terminalSwitchRecoveryGate(id string) *runtime.APIError {
	if _, err := s.stateStore.TerminalSwitch(id); err == nil {
		return apiError(runtime.CodeConflict, "Terminal switch recovery is pending. Use Stop to complete recovery.")
	} else if !errors.Is(err, state.ErrNotFound) {
		return apiError(runtime.CodeInternal, "Could not read terminal switch recovery.")
	}
	return nil
}

func (s *Server) recoverTerminalSwitches() {
	ids, err := s.stateStore.ListTerminalSwitches()
	if err != nil {
		s.log.Warn("read interrupted terminal switches", "err", err)
		return
	}
	for _, id := range ids {
		if err := s.recoverTerminalSwitch(id); err != nil {
			s.log.Warn("terminal switch recovery pending", "agent_id", id, "err", err)
		}
	}
}

// recoverTerminalSwitch runs before request handling or under the lifecycle
// claim after Stop. A source that still owns its running generation can be
// left in place. Any unpublished target must be disposed before restoring the
// frozen archive checkpoint.
func (s *Server) recoverTerminalSwitch(id string) error {
	c, err := s.stateStore.TerminalSwitch(id)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	row, err := s.stateStore.ReadRunning(id)
	if err == nil && row.Generation == c.Generation {
		if err := s.stateStore.DeleteTerminalSwitch(id); err != nil {
			return err
		}
		s.touchState(id)
		return nil
	}
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return err
	}
	if err := s.reapOrphanRuntime(id); err != nil {
		return err
	}
	if err := s.stateStore.RestoreSwitchSource(c.Source, c.Snapshot); err != nil {
		return err
	}
	if err := s.appendRestoredSessionMeta(c.Source, c.Snapshot); err != nil {
		return err
	}
	// Publish only after the checkpoint is gone, so the dashboard never
	// keeps a recovery that Stop already completed.
	if err := s.stateStore.DeleteTerminalSwitch(id); err != nil {
		return err
	}
	s.touchState(id)
	return nil
}
