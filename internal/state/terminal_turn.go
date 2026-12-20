package state

import "fmt"

// WriteTerminalTurn publishes correlated terminal evidence and its optional
// prompt budget reset in the same transaction. The runtime owns event ordering.
func (s *Store) WriteTerminalTurn(agentID, generation, session, promptID, status, event string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.QueryRow(`SELECT agent_id FROM running WHERE agent_id = ? AND generation = ? AND session_id = ? AND interface = 'terminal'`,
		agentID, generation, session).Scan(&agentID); err != nil {
		return fmt.Errorf("terminal turn generation no longer owns the conversation: %w", err)
	}
	if promptID != "" {
		if err := resetTurnBudgetTx(tx, agentID, promptID, TurnOrigin{}); err != nil {
			return err
		}
	}
	if err := applyStatusHook(tx, HookPayload{AgentID: agentID, State: status, LastTrace: event}, timeNow()); err != nil {
		return err
	}
	return tx.Commit()
}
