package state

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// TerminalSwitchCheckpoint keeps the source archive recoverable across
// interruption after cutover. It stores frozen session metadata without any
// resolved environment values, hook tokens or process credentials.
type TerminalSwitchCheckpoint struct {
	Source     Agent
	Snapshot   SessionSnapshot
	Generation string
}

func (s *Store) SaveTerminalSwitch(c TerminalSwitchCheckpoint) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO terminal_switches(agent_id, source_checkpoint) VALUES (?, ?)`, c.Source.AgentID, data)
	return err
}

func (s *Store) TerminalSwitch(agentID string) (TerminalSwitchCheckpoint, error) {
	var c TerminalSwitchCheckpoint
	var data []byte
	err := s.db.QueryRow(`SELECT source_checkpoint FROM terminal_switches WHERE agent_id = ?`, agentID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(data, &c)
	return c, err
}

func (s *Store) ListTerminalSwitches() ([]string, error) {
	rows, err := s.db.Query(`SELECT agent_id FROM terminal_switches ORDER BY agent_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) DeleteTerminalSwitch(id string) error {
	_, err := s.db.Exec(`DELETE FROM terminal_switches WHERE agent_id = ?`, id)
	return err
}
