package state

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// TerminalStart owns an unpublished view. A zero PID means the bootstrap
// has never been permitted to execute the provider.
type TerminalStart struct {
	RunningEntry
	Handle string
	Fresh  bool
	// Prior is the committed archive a Resume started from. It stays
	// authoritative until the running row commits, and every cleanup path
	// restores it before releasing the reservation.
	Prior *TerminalStartPrior
	// Reason is the last cleanup failure, shown with Stop.
	Reason string
}

// TerminalStartPrior is the frozen identity and session snapshot of a
// stopped conversation. It holds no environment values or credentials.
type TerminalStartPrior struct {
	Agent    Agent
	Snapshot SessionSnapshot
}

func (s *Store) ReserveTerminalStart(agentID, generation, driver, handle string, fresh bool, prior *TerminalStartPrior) error {
	var encoded []byte
	if prior != nil {
		var err error
		if encoded, err = json.Marshal(prior); err != nil {
			return err
		}
	}
	result, err := s.db.Exec(`INSERT INTO terminal_starts(agent_id, generation, driver, handle, fresh, prior_session)
SELECT ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM running WHERE agent_id = ?)`,
		agentID, generation, driver, handle, fresh, encoded, agentID)
	return terminalStartMutation(result, err)
}

func (s *Store) BindTerminalStart(r RunningEntry) error {
	result, err := s.db.Exec(`UPDATE terminal_starts SET pid = ?, birth_us = ?, boot_id = ?, start_ticks = ?, driver_ids = ?, tty = ?
WHERE agent_id = ? AND generation = ? AND driver = ? AND pid = 0`,
		r.PID, r.ProcessBirth.UnixUS, r.ProcessBirth.BootID, r.ProcessBirth.StartTicks, encodeDriverIDs(r.DriverIDs), r.TTY, r.AgentID, r.Generation, r.Driver)
	return terminalStartMutation(result, err)
}

// MarkTerminalStartPending records why cleanup of this reservation remains
// owed, so the dashboard can explain the Stop that retries it.
func (s *Store) MarkTerminalStartPending(agentID, generation, reason string) error {
	if len(reason) > 1024 {
		reason = reason[:1024]
	}
	_, err := s.db.Exec(`UPDATE terminal_starts SET reason = ? WHERE agent_id = ? AND generation = ?`, reason, agentID, generation)
	return err
}

func (s *Store) ReadTerminalStart(agentID string) (TerminalStart, error) {
	var start TerminalStart
	var ids string
	var prior []byte
	start.AgentID, start.Interface = agentID, "terminal"
	err := s.db.QueryRow(`SELECT generation, driver, handle, pid, birth_us, boot_id, start_ticks, driver_ids, tty, fresh, prior_session, reason
FROM terminal_starts WHERE agent_id = ?`, agentID).Scan(&start.Generation, &start.Driver, &start.Handle, &start.PID,
		&start.ProcessBirth.UnixUS, &start.ProcessBirth.BootID, &start.ProcessBirth.StartTicks, &ids, &start.TTY, &start.Fresh, &prior, &start.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return TerminalStart{}, ErrNotFound
	}
	if err != nil {
		return TerminalStart{}, err
	}
	start.DriverIDs = decodeDriverIDs(ids)
	if len(prior) > 0 {
		start.Prior = &TerminalStartPrior{}
		if err := json.Unmarshal(prior, start.Prior); err != nil {
			return TerminalStart{}, err
		}
	}
	return start, nil
}

func (s *Store) ListTerminalStarts() ([]string, error) {
	rows, err := s.db.Query(`SELECT agent_id FROM terminal_starts ORDER BY agent_id`)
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

func (s *Store) DeleteTerminalStart(agentID, generation string) error {
	_, err := s.db.Exec(`DELETE FROM terminal_starts WHERE agent_id = ? AND generation = ?`, agentID, generation)
	return err
}

func (s *Store) CommitTerminalStart(r RunningEntry, native bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`DELETE FROM terminal_starts WHERE agent_id = ? AND generation = ? AND pid = ? AND birth_us = ? AND boot_id = ? AND start_ticks = ?`,
		r.AgentID, r.Generation, r.PID, r.ProcessBirth.UnixUS, r.ProcessBirth.BootID, r.ProcessBirth.StartTicks)
	if err := terminalStartMutation(result, err); err != nil {
		return err
	}
	if err := writeRunning(tx, r); err != nil {
		return err
	}
	if native {
		if err := applyStatusHook(tx, HookPayload{AgentID: r.AgentID, State: "idle", LastTrace: "root_started"}, timeNow()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func terminalStartMutation(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrNotFound
	}
	return err
}
