package state

import (
	"database/sql"
	"errors"
)

// AntigravityForkAttempt owns an unpublished provider child across shutdown
// and restart. The owner survives local candidate cleanup.
type AntigravityForkAttempt struct {
	SourceAgent, SourceSession, SourceGeneration   string
	SourceRevision, SourceSeq                      int64
	Binding, Attempt, CandidateAgent, ChildSession string
	PID                                            int
	ProcessBirth                                   ProcessProof
}

const antigravityForkColumns = `source_agent, source_session, source_generation, source_revision, source_seq,
binding, attempt, candidate_agent, child_session, pid, process_birth_us, boot_id, start_ticks`

func scanAntigravityFork(row interface{ Scan(...any) error }) (AntigravityForkAttempt, error) {
	var a AntigravityForkAttempt
	err := row.Scan(&a.SourceAgent, &a.SourceSession, &a.SourceGeneration, &a.SourceRevision, &a.SourceSeq,
		&a.Binding, &a.Attempt, &a.CandidateAgent, &a.ChildSession, &a.PID, &a.ProcessBirth.UnixUS, &a.ProcessBirth.BootID, &a.ProcessBirth.StartTicks)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return a, err
}

func (s *Store) ReadAntigravityFork(source string) (AntigravityForkAttempt, error) {
	return scanAntigravityFork(s.db.QueryRow(`SELECT `+antigravityForkColumns+` FROM antigravity_fork_attempts WHERE source_agent=?`, source))
}

func (s *Store) PendingAntigravityForks() ([]AntigravityForkAttempt, error) {
	rows, err := s.db.Query(`SELECT ` + antigravityForkColumns + ` FROM antigravity_fork_attempts ORDER BY attempt`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pending []AntigravityForkAttempt
	for rows.Next() {
		attempt, err := scanAntigravityFork(rows)
		if err != nil {
			return nil, err
		}
		pending = append(pending, attempt)
	}
	return pending, rows.Err()
}

func (s *Store) BeginAntigravityFork(a AntigravityForkAttempt) error {
	_, err := s.db.Exec(`INSERT INTO antigravity_fork_attempts(`+antigravityForkColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.SourceAgent, a.SourceSession, a.SourceGeneration, a.SourceRevision, a.SourceSeq, a.Binding, a.Attempt,
		a.CandidateAgent, "", a.PID, a.ProcessBirth.UnixUS, a.ProcessBirth.BootID, a.ProcessBirth.StartTicks)
	return err
}

func (s *Store) RecordAntigravityChild(attempt, session string) error {
	res, err := s.db.Exec(`UPDATE antigravity_fork_attempts SET child_session=? WHERE attempt=? AND source_session<>?
AND child_session IN ('', ?) AND NOT EXISTS(SELECT 1 FROM sessions WHERE last_session_id=?)
AND NOT EXISTS(SELECT 1 FROM antigravity_fork_attempts WHERE child_session=? AND attempt<>?)`,
		session, attempt, session, session, session, session, attempt)
	return requireForkRow(res, err)
}

func (s *Store) NativeSessionUnused(session string) bool {
	var unused bool
	err := s.db.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM sessions WHERE last_session_id=?)
AND NOT EXISTS(SELECT 1 FROM antigravity_fork_attempts WHERE child_session=?)`, session, session).Scan(&unused)
	return err == nil && unused
}

func (s *Store) ClearAntigravityFork(attempt string) error {
	res, err := s.db.Exec(`DELETE FROM antigravity_fork_attempts WHERE attempt=?`, attempt)
	return requireForkRow(res, err)
}

// PublishAntigravityFork commits the child identity, running row, status and
// disposal release in the transaction that indexes the private prefix.
func PublishAntigravityFork(tx *sql.Tx, attempt string, agent Agent, r RunningEntry, st Status) error {
	res, err := tx.Exec(`DELETE FROM antigravity_fork_attempts WHERE attempt=? AND candidate_agent=? AND child_session=?
AND EXISTS(SELECT 1 FROM agents a JOIN sessions s ON s.agent_id=a.agent_id
           WHERE a.agent_id=source_agent AND a.archived=0 AND s.last_session_id=source_session)
AND COALESCE((SELECT generation FROM running WHERE agent_id=source_agent), '')=source_generation
AND COALESCE((SELECT MAX(revision) FROM edit_transitions
              WHERE agent_id=source_agent AND phase IN ('committing','committed')), 0)=source_revision`,
		attempt, agent.AgentID, r.SessionID)
	if err := requireForkRow(res, err); err != nil {
		return err
	}
	if err := writeAgent(tx, agent); err != nil {
		return err
	}
	if err := writeRunning(tx, r); err != nil {
		return err
	}
	return writeStatus(tx, st)
}

func requireForkRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrEditConflict
	}
	return nil
}
