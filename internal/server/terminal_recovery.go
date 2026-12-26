package server

import (
	"encoding/json"
	"errors"
	"time"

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

func (l *agentLifecycle) recoverTerminalSwitches() {
	ids, err := l.store.ListTerminalSwitches()
	if err != nil {
		l.log.Warn("read interrupted terminal switches", "err", err)
		return
	}
	for _, id := range ids {
		if err := l.recoverTerminalSwitch(id); err != nil {
			l.log.Warn("terminal switch recovery pending", "agent_id", id, "err", err)
		}
	}
}

// recoverTerminalSwitch runs before request handling or under the lifecycle
// claim after Stop. A source that still owns its running generation can be
// left in place. Any unpublished target must be disposed before restoring the
// frozen archive checkpoint.
func (l *agentLifecycle) recoverTerminalSwitch(id string) error {
	c, err := l.store.TerminalSwitch(id)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	row, err := l.store.ReadRunning(id)
	if err == nil && row.Generation == c.Generation {
		if err := l.store.DeleteTerminalSwitch(id); err != nil {
			return err
		}
		l.touch(id)
		return nil
	}
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return err
	}
	if err := l.reapOrphanRuntime(id); err != nil {
		return err
	}
	if err := l.store.RestoreSwitchSource(c.Source, c.Snapshot); err != nil {
		return err
	}
	if err := l.appendRestoredSessionMeta(c.Source, c.Snapshot); err != nil {
		return err
	}
	// Publish only after the checkpoint is gone, so the dashboard never
	// keeps a recovery that Stop already completed.
	if err := l.store.DeleteTerminalSwitch(id); err != nil {
		return err
	}
	l.touch(id)
	return nil
}

// appendRestoredSessionMeta commits the previous selection as the stopped
// agent's newest session record, through the same journal and index path a
// start uses.
func (l *agentLifecycle) appendRestoredSessionMeta(a state.Agent, snap state.SessionSnapshot) error {
	data, err := json.Marshal(runtime.RestoredSessionMeta(a, snap))
	if err != nil {
		return err
	}
	_, err = l.registry.AppendHistory(a.AgentID, runtime.CommitRequest{Event: runtime.Event{
		Type: runtime.EvSessionMeta, Data: data, Ts: runtime.EventTime(time.Now()),
	}})
	return err
}
