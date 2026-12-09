package state

import (
	"database/sql"
	"errors"
	"fmt"
)

// MaxCursorBytes bounds an opaque provider cursor id (TS-02.R72).
const MaxCursorBytes = 256

// TurnCursor is the provider conversation point before one root turn
// (TS-04.R126, TS-02.R72): an opaque id, the actions it supports and the
// native session it names. It never holds transcript content.
type TurnCursor struct {
	AgentID   string
	PromptSeq int64 // the root turn's person message sequence
	CursorID  string
	Fork      bool
	Rewind    bool
	SessionID string
}

// UpsertTurnCursor records a root turn's cursor; a repeat replaces it with the
// latest one idempotently.
func (s *Store) UpsertTurnCursor(c TurnCursor) error {
	if c.AgentID == "" || c.PromptSeq <= 0 || c.CursorID == "" || len(c.CursorID) > MaxCursorBytes || c.SessionID == "" {
		return fmt.Errorf("state: invalid turn cursor")
	}
	_, err := s.db.Exec(`INSERT INTO turn_cursors(agent_id, prompt_seq, cursor_id, fork, rewind, session_id, updated_at)
VALUES(?,?,?,?,?,?,?) ON CONFLICT(agent_id, prompt_seq) DO UPDATE SET cursor_id=excluded.cursor_id, fork=excluded.fork,
rewind=excluded.rewind, session_id=excluded.session_id, updated_at=excluded.updated_at`,
		c.AgentID, c.PromptSeq, c.CursorID, c.Fork, c.Rewind, c.SessionID, nowUTC())
	if err != nil {
		return fmt.Errorf("state: record turn cursor: %w", err)
	}
	return nil
}

// activeCursorFilter excludes a cursor whose turn a committed revision
// superseded: it is retained but never selected (TS-02.R72).
const activeCursorFilter = `NOT EXISTS (SELECT 1 FROM edit_transitions e WHERE e.agent_id = c.agent_id
AND e.phase IN ('committing','committed') AND c.prompt_seq BETWEEN e.replaces_from AND e.replaces_through)`

// ActiveTurnCursor returns the selectable cursor of the root turn begun by the
// person message at promptSeq, ErrNotFound when none.
func (s *Store) ActiveTurnCursor(agentID string, promptSeq int64) (TurnCursor, error) {
	c := TurnCursor{AgentID: agentID, PromptSeq: promptSeq}
	err := s.db.QueryRow(`SELECT cursor_id, fork, rewind, session_id FROM turn_cursors c
WHERE c.agent_id=? AND c.prompt_seq=? AND `+activeCursorFilter, agentID, promptSeq).Scan(&c.CursorID, &c.Fork, &c.Rewind, &c.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return TurnCursor{}, ErrNotFound
	}
	if err != nil {
		return TurnCursor{}, fmt.Errorf("state: read turn cursor: %w", err)
	}
	return c, nil
}

// ActiveTurnCursors returns the agent's selectable cursors by prompt sequence.
func (s *Store) ActiveTurnCursors(agentID string) (map[int64]TurnCursor, error) {
	rows, err := s.db.Query(`SELECT prompt_seq, cursor_id, fork, rewind, session_id FROM turn_cursors c
WHERE c.agent_id=? AND `+activeCursorFilter, agentID)
	if err != nil {
		return nil, fmt.Errorf("state: read turn cursors: %w", err)
	}
	defer rows.Close()
	out := map[int64]TurnCursor{}
	for rows.Next() {
		c := TurnCursor{AgentID: agentID}
		if err := rows.Scan(&c.PromptSeq, &c.CursorID, &c.Fork, &c.Rewind, &c.SessionID); err != nil {
			return nil, fmt.Errorf("state: scan turn cursor: %w", err)
		}
		out[c.PromptSeq] = c
	}
	return out, rows.Err()
}
