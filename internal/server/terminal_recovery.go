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
