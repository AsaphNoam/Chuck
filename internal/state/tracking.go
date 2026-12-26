package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// TrackedFile summarizes transcript activity for one distinct path.
type TrackedFile struct {
	Path      string           `json:"path"`
	EditCount int              `json:"edit_count"`
	FirstSeq  int64            `json:"first_seq"`
	LastSeq   int64            `json:"last_seq"`
	FirstTs   string           `json:"first_ts"`
	LastTs    string           `json:"last_ts"`
	HasDiff   bool             `json:"has_diff"`
	DiffRefs  []map[string]any `json:"diff_refs"`
}

// TrackedCommand records one command and its last observed outcome.
type TrackedCommand struct {
	Command    string `json:"command"`
	Seq        int64  `json:"seq"`
	Ts         string `json:"ts"`
	ToolCallID string `json:"tool_call_id"`
	ExitStatus string `json:"exit_status"`
	ExitError  string `json:"exit_error"`
}

// HasTrackedFile checks the exact path recorded for this agent.
func (s *Store) HasTrackedFile(ctx context.Context, agentID, path string) (bool, error) {
	var found int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM tracked_files WHERE agent_id = ? AND path = ? LIMIT 1`, agentID, path).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// ListTrackedFiles returns an agent's tracked paths, most recently touched first.
func (s *Store) ListTrackedFiles(ctx context.Context, agentID string) ([]TrackedFile, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT path, edit_count, first_seq, last_seq, first_ts, last_ts, has_diff, diff_refs
FROM tracked_files
WHERE agent_id = ?
ORDER BY last_ts DESC`, agentID)
	if err != nil {
		return nil, fmt.Errorf("files: query: %w", err)
	}
	defer rows.Close()
	out := []TrackedFile{}
	for rows.Next() {
		var f TrackedFile
		var hasDiff int
		var diffRefsRaw string
		if err := rows.Scan(&f.Path, &f.EditCount, &f.FirstSeq, &f.LastSeq, &f.FirstTs, &f.LastTs, &hasDiff, &diffRefsRaw); err != nil {
			return nil, fmt.Errorf("files: scan: %w", err)
		}
		f.HasDiff = hasDiff == 1
		if err := json.Unmarshal([]byte(diffRefsRaw), &f.DiffRefs); err != nil || f.DiffRefs == nil {
			f.DiffRefs = []map[string]any{}
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("files: rows: %w", err)
	}
	return out, nil
}

// ListTrackedCommands returns an agent's command history in descending sequence order.
func (s *Store) ListTrackedCommands(ctx context.Context, agentID string) ([]TrackedCommand, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT command, seq, ts, tool_call_id, exit_status, exit_error
FROM tracked_commands
WHERE agent_id = ?
ORDER BY seq DESC`, agentID)
	if err != nil {
		return nil, fmt.Errorf("commands: query: %w", err)
	}
	defer rows.Close()
	out := []TrackedCommand{}
	for rows.Next() {
		var c TrackedCommand
		if err := rows.Scan(&c.Command, &c.Seq, &c.Ts, &c.ToolCallID, &c.ExitStatus, &c.ExitError); err != nil {
			return nil, fmt.Errorf("commands: scan: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("commands: rows: %w", err)
	}
	return out, nil
}
