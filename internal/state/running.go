package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ReadRunning returns one running entry by agent id.
func (s *Store) ReadRunning(id string) (RunningEntry, error) {
	var r RunningEntry
	var startedAt, driverIDs string
	err := s.db.QueryRow(`
SELECT agent_id, pid, session_id, interface, tty, driver, driver_ids, hook_token, started_at, fast_available, steering_available, generation, process_birth_us, boot_id, start_ticks, checkout_path, checkout_identity
FROM running
WHERE agent_id = ?`, id).Scan(
		&r.AgentID, &r.PID, &r.SessionID, &r.Interface, &r.TTY, &r.Driver, &driverIDs, &r.HookToken, &startedAt, &r.FastAvailable, &r.SteeringAvailable, &r.Generation, &r.ProcessBirth.UnixUS, &r.ProcessBirth.BootID, &r.ProcessBirth.StartTicks,
		&r.CheckoutPath, &r.CheckoutIdentity,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return RunningEntry{}, ErrNotFound
	}
	if err != nil {
		return RunningEntry{}, fmt.Errorf("state: read running: %w", err)
	}
	r.DriverIDs = decodeDriverIDs(driverIDs)
	r.StartedAt, err = parseTime(startedAt)
	if err != nil {
		return RunningEntry{}, wrapTimeErr("running.started_at", err)
	}
	return r, nil
}

// DisableRunningSteering records a confirmed refusal on its owning process.
func (s *Store) DisableRunningSteering(id, generation, session string) (bool, error) {
	result, err := s.db.Exec(`UPDATE running SET steering_available=0
WHERE agent_id=? AND generation=? AND session_id=? AND steering_available<>0`, id, generation, session)
	if err != nil {
		return false, err
	}
	updated, err := result.RowsAffected()
	return updated != 0, err
}

// DisableRunningBackgroundTaskStop updates only the Stop capability of the
// running owner that received the definitive method refusal.
func (s *Store) DisableRunningBackgroundTaskStop(id, generation, session string, reason BackgroundTaskStopReason) (bool, error) {
	result, err := s.db.Exec(`UPDATE sessions
SET runtime_capabilities_json=json_set(runtime_capabilities_json, '$.background_task_stop', json('false'), '$.background_task_stop_refusal', ?)
WHERE agent_id=? AND last_session_id=?
AND EXISTS(SELECT 1 FROM running WHERE agent_id=? AND generation=? AND session_id=?)`,
		reason, id, session, id, generation, session)
	if err != nil {
		return false, err
	}
	updated, err := result.RowsAffected()
	return updated != 0, err
}

// ProcessProof stores either Darwin's kernel timestamp or Linux's boot-scoped
// start ticks. Linux never derives the second form from a legacy timestamp.
type ProcessProof struct {
	UnixUS     int64
	BootID     string
	StartTicks int64
}

func (p ProcessProof) IsZero() bool { return p == (ProcessProof{}) }

// Older edit and sidecar receipts encoded birth as a time.Time string.
func (p *ProcessProof) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var legacy time.Time
		if err := json.Unmarshal(data, &legacy); err != nil {
			return err
		}
		*p = ProcessProof{}
		if !legacy.IsZero() {
			p.UnixUS = legacy.UnixMicro()
		}
		return nil
	}
	type proof ProcessProof
	return json.Unmarshal(data, (*proof)(p))
}

// WriteRunning inserts or updates a running entry.
func (s *Store) WriteRunning(r RunningEntry) error {
	return writeRunning(s.db, r)
}

// WriteConfirmedChatStart joins the indexer's session transaction.
func WriteConfirmedChatStart(tx *sql.Tx, agent Agent, r RunningEntry, st Status) error {
	if err := writeRunning(tx, r); err != nil {
		return err
	}
	if err := writeStatus(tx, st); err != nil {
		return err
	}
	return writeAgentRuntimeIdentity(tx, agent)
}

func writeRunning(db statusExecer, r RunningEntry) error {
	_, err := db.Exec(`
INSERT INTO running(agent_id, pid, session_id, interface, tty, driver, driver_ids, hook_token, started_at, fast_available, steering_available, generation, process_birth_us, boot_id, start_ticks, checkout_path, checkout_identity)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(agent_id) DO UPDATE SET
    pid = excluded.pid,
    session_id = excluded.session_id,
    interface = excluded.interface,
    tty = excluded.tty,
    driver = excluded.driver,
    driver_ids = excluded.driver_ids,
    hook_token = excluded.hook_token,
    started_at = excluded.started_at,
    fast_available = excluded.fast_available,
    steering_available = excluded.steering_available,
    generation = excluded.generation,
    process_birth_us = excluded.process_birth_us,
    boot_id = excluded.boot_id,
    start_ticks = excluded.start_ticks,
    checkout_path = excluded.checkout_path,
    checkout_identity = excluded.checkout_identity`,
		r.AgentID, r.PID, r.SessionID, r.Interface, r.TTY, r.Driver, encodeDriverIDs(r.DriverIDs), r.HookToken, formatTime(r.StartedAt), r.FastAvailable, r.SteeringAvailable, r.Generation, r.ProcessBirth.UnixUS, r.ProcessBirth.BootID, r.ProcessBirth.StartTicks,
		r.CheckoutPath, r.CheckoutIdentity,
	)
	if err != nil {
		return fmt.Errorf("state: write running: %w", err)
	}
	return nil
}

// ListRunning returns all running entries.
func (s *Store) ListRunning() ([]RunningEntry, error) {
	rows, err := s.db.Query(`
SELECT agent_id, pid, session_id, interface, tty, driver, driver_ids, hook_token, started_at, fast_available, steering_available, generation, process_birth_us, boot_id, start_ticks, checkout_path, checkout_identity
FROM running
ORDER BY started_at, agent_id`)
	if err != nil {
		return nil, fmt.Errorf("state: list running: %w", err)
	}
	defer rows.Close()

	out := []RunningEntry{}
	for rows.Next() {
		var r RunningEntry
		var startedAt, driverIDs string
		if err := rows.Scan(&r.AgentID, &r.PID, &r.SessionID, &r.Interface, &r.TTY, &r.Driver, &driverIDs, &r.HookToken, &startedAt, &r.FastAvailable, &r.SteeringAvailable, &r.Generation, &r.ProcessBirth.UnixUS, &r.ProcessBirth.BootID, &r.ProcessBirth.StartTicks, &r.CheckoutPath, &r.CheckoutIdentity); err != nil {
			return nil, fmt.Errorf("state: scan running: %w", err)
		}
		r.DriverIDs = decodeDriverIDs(driverIDs)
		r.StartedAt, err = parseTime(startedAt)
		if err != nil {
			return nil, wrapTimeErr("running.started_at", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate running: %w", err)
	}
	return out, nil
}

// ValidateHookToken checks that the given token matches the hook_token in the
// running row for agentID. Returns ErrNotFound if no running row, ErrTokenMismatch
// if the token is wrong.
func (s *Store) ValidateHookToken(agentID, token string) error {
	var stored string
	err := s.db.QueryRow(`SELECT hook_token FROM running WHERE agent_id = ?`, agentID).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("state: validate token: %w", err)
	}
	if stored == "" || stored != token {
		return ErrTokenMismatch
	}
	return nil
}

// RetireRunningHooks revokes admission without releasing cleanup ownership.
func (s *Store) RetireRunningHooks(agentID, generation string) error {
	_, err := s.db.Exec(`UPDATE running SET hook_token = '' WHERE agent_id = ? AND generation = ?`, agentID, generation)
	return err
}

// encodeDriverIDs marshals the driver-id map to a JSON object string for the
// running.driver_ids column. A nil/empty map becomes "{}".
func encodeDriverIDs(ids map[string]string) string {
	if len(ids) == 0 {
		return "{}"
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// decodeDriverIDs parses the driver_ids column; an empty/"{}"/invalid value
// yields a nil map (omitted from the API JSON).
func decodeDriverIDs(s string) map[string]string {
	if s == "" || s == "{}" {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

// DeleteRunningRetainingSession deletes a running row after copying its
// nonempty native session ID into the durable session snapshot, so a later
// Resume reopens that conversation (TS-02.R54). Terminal teardown and orphan
// reconciliation use it; an empty ID never replaces a known one.
func (s *Store) DeleteRunningRetainingSession(agentID, generation string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("state: delete running: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
UPDATE sessions SET last_session_id = (
    SELECT session_id FROM running WHERE agent_id = ? AND generation = ?
)
WHERE agent_id = ? AND EXISTS (
    SELECT 1 FROM running WHERE agent_id = ? AND session_id <> '' AND generation = ?
)`, agentID, generation, agentID, agentID, generation); err != nil {
		return fmt.Errorf("state: retain running session id: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM running WHERE agent_id = ? AND generation = ?`, agentID, generation); err != nil {
		return fmt.Errorf("state: delete running: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("state: delete running: %w", err)
	}
	return nil
}

// DeleteRunning deletes one running entry.
func (s *Store) DeleteRunning(id string) error {
	if _, err := s.db.Exec(`DELETE FROM running WHERE agent_id = ?`, id); err != nil {
		return fmt.Errorf("state: delete running: %w", err)
	}
	return nil
}
