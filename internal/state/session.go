package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// SessionSnapshot holds the frozen launch config stored in the sessions table.
// Resume rebuilds a LaunchSpec from this snapshot (not from current role/project files).
type SessionSnapshot struct {
	AgentID        string
	Name           string
	Role           string
	Project        string
	Backend        string
	Model          string
	Effort         string
	Fast           bool
	Interface      string
	TerminalDriver string
	Group          string
	Cwd            string
	// WorkspaceID is the frozen pipeline run workspace of Cwd, empty outside
	// one (TS-12.R14). Resume and switch re-resolve readiness through it.
	WorkspaceID   string
	SystemPrompt  string
	HistoryPrimer string // bounded bridge for the current native conversation, separate from persona
	ChuckAware    bool
	EnvKeys       []string // key names only; values re-resolved at resume time
	// Frozen composed-config: resolved once at launch and read back verbatim on
	// resume/switch (techspec §12.4). NOT re-derived from current role/project.
	SkipPermissions bool
	AddDirs         []string
	// LaunchConfig is the frozen federation launch object (Phase 7 §2.5), stored
	// verbatim as sessions.launch_config_json. Resume rebuilds from this rather
	// than re-resolving the source. Empty object when the backend was unbound.
	LaunchConfig json.RawMessage
	// ExecutionContract is the frozen effective native selection
	// (TS-02.R53); nil for a legacy row.
	ExecutionContract *ExecutionContract
	LastSessionID     string
	LastSeq           int64
	LastContextPct    float64
	// LastContext is the exact pair recorded with LastContextPct, or nil when
	// raw counts are unknown (TS-02.R39).
	LastContext *ContextCounts
	CreatedAt   string
	// RuntimeCapabilities is the last handshake's frozen advertisement
	// (TS-02.R35): a stopped-session affordance, never authority for a new peer.
	RuntimeCapabilities RuntimeCapabilities
}

func (s *Store) ReplaceRuntimeCapabilities(id, generation, session string, caps RuntimeCapabilities, steering bool) error {
	data, err := json.Marshal(caps)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`UPDATE sessions SET runtime_capabilities_json=? WHERE agent_id=? AND last_session_id=?
AND EXISTS(SELECT 1 FROM running WHERE agent_id=? AND generation=? AND session_id=?)`,
		string(data), id, session, id, generation, session)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE running SET steering_available=? WHERE agent_id=? AND generation=? AND session_id=?`, steering, id, generation, session); err != nil {
		return err
	}
	return tx.Commit()
}

// normalizeLaunchConfig returns the stored launch-config JSON as a RawMessage,
// collapsing the empty/default document to nil so callers can treat "no binding"
// uniformly.
func normalizeLaunchConfig(raw string) json.RawMessage {
	if raw == "" || raw == "{}" {
		return nil
	}
	return json.RawMessage(raw)
}

// ReadSession returns the frozen launch snapshot for the given agent_id.
// Returns ErrNotFound if no sessions row exists for the agent.
func (s *Store) ReadSession(agentID string) (SessionSnapshot, error) {
	var snap SessionSnapshot
	var envKeysJSON string
	var addDirsJSON string
	var launchConfigJSON, capabilitiesJSON string
	var contractJSON *string
	var lastUsed, lastSize sql.NullInt64
	err := s.db.QueryRow(`
SELECT agent_id, name, role, project, backend, model, effort, fast, interface, grp, cwd, system_prompt, chuck_aware,
       env_keys, skip_permissions, add_dirs, launch_config_json, last_session_id, last_seq, last_context_pct,
       last_context_used, last_context_size, created_at, runtime_capabilities_json, history_primer, execution_contract_json,
       workspace_id, terminal_driver
FROM sessions WHERE agent_id = ?`, agentID).Scan(
		&snap.AgentID, &snap.Name, &snap.Role, &snap.Project,
		&snap.Backend, &snap.Model, &snap.Effort, &snap.Fast, &snap.Interface, &snap.Group,
		&snap.Cwd, &snap.SystemPrompt, &snap.ChuckAware, &envKeysJSON, &snap.SkipPermissions, &addDirsJSON, &launchConfigJSON,
		&snap.LastSessionID, &snap.LastSeq, &snap.LastContextPct, &lastUsed, &lastSize, &snap.CreatedAt,
		&capabilitiesJSON, &snap.HistoryPrimer, &contractJSON, &snap.WorkspaceID, &snap.TerminalDriver,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionSnapshot{}, ErrNotFound
	}
	if err != nil {
		return SessionSnapshot{}, fmt.Errorf("state: read session: %w", err)
	}
	if err := json.Unmarshal([]byte(envKeysJSON), &snap.EnvKeys); err != nil {
		snap.EnvKeys = nil
	}
	if err := json.Unmarshal([]byte(addDirsJSON), &snap.AddDirs); err != nil {
		snap.AddDirs = nil
	}
	snap.LaunchConfig = normalizeLaunchConfig(launchConfigJSON)
	snap.ExecutionContract = decodeExecutionContract(contractJSON)
	snap.RuntimeCapabilities = DecodeRuntimeCapabilities(capabilitiesJSON)
	snap.LastContext = contextCountsFromColumns(lastUsed, lastSize)
	return snap, nil
}

// ListInactiveSessions returns sessions rows that have no matching running row,
// filtered by role and/or project (empty = wildcard), ordered by updated_at DESC.
func (s *Store) ListInactiveSessions(role, project string) ([]SessionSnapshot, error) {
	q := `
SELECT s.agent_id, s.name, s.role, s.project, s.backend, s.model, s.effort, s.fast, s.interface, s.grp,
       s.cwd, s.system_prompt, s.chuck_aware, s.env_keys, s.skip_permissions, s.add_dirs, s.launch_config_json,
       s.last_session_id, s.last_seq, s.last_context_pct, s.last_context_used, s.last_context_size, s.created_at, s.history_primer, s.terminal_driver
FROM sessions s
LEFT JOIN running r ON r.agent_id = s.agent_id
WHERE r.agent_id IS NULL`
	args := []any{}
	if role != "" {
		q += " AND s.role = ?"
		args = append(args, role)
	}
	if project != "" {
		q += " AND s.project = ?"
		args = append(args, project)
	}
	q += " ORDER BY s.updated_at DESC"

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("state: list inactive sessions: %w", err)
	}
	defer rows.Close()
	var out []SessionSnapshot
	for rows.Next() {
		var snap SessionSnapshot
		var envKeysJSON, addDirsJSON, launchConfigJSON string
		var lastUsed, lastSize sql.NullInt64
		if err := rows.Scan(
			&snap.AgentID, &snap.Name, &snap.Role, &snap.Project,
			&snap.Backend, &snap.Model, &snap.Effort, &snap.Fast, &snap.Interface, &snap.Group,
			&snap.Cwd, &snap.SystemPrompt, &snap.ChuckAware, &envKeysJSON, &snap.SkipPermissions, &addDirsJSON, &launchConfigJSON,
			&snap.LastSessionID, &snap.LastSeq, &snap.LastContextPct, &lastUsed, &lastSize, &snap.CreatedAt, &snap.HistoryPrimer, &snap.TerminalDriver,
		); err != nil {
			return nil, fmt.Errorf("state: scan inactive session: %w", err)
		}
		if err := json.Unmarshal([]byte(envKeysJSON), &snap.EnvKeys); err != nil {
			snap.EnvKeys = nil
		}
		if err := json.Unmarshal([]byte(addDirsJSON), &snap.AddDirs); err != nil {
			snap.AddDirs = nil
		}
		snap.LaunchConfig = normalizeLaunchConfig(launchConfigJSON)
		snap.LastContext = contextCountsFromColumns(lastUsed, lastSize)
		out = append(out, snap)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: list inactive sessions: %w", err)
	}
	return out, nil
}
