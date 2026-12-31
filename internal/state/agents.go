package state

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/attachment"
)

var randRead = rand.Read

// NewAgentID generates "a_" + 6 lowercase hex chars and retries collisions
// against existing agents and identities reserved by other commands.
func (s *Store) NewAgentID() (string, error) {
	return newAgentID(s.db)
}

func newAgentID(q thinkTankQueryer) (string, error) {
	for i := 0; i < 10; i++ {
		var b [3]byte
		if _, err := randRead(b[:]); err != nil {
			return "", fmt.Errorf("state: read random: %w", err)
		}
		id := "a_" + hex.EncodeToString(b[:])
		var exists int
		err := q.QueryRow(`SELECT 1 FROM agents WHERE agent_id = ?
 UNION ALL SELECT 1 FROM think_tank_members WHERE agent_id = ?
 UNION ALL SELECT 1 FROM think_tank_annotation_launches WHERE agent_id = ?
 UNION ALL SELECT 1 FROM follow_up_revisits WHERE target_agent_id = ?
   AND target_kind = 'new' AND state NOT IN ('delivered','discarded')
 UNION ALL SELECT 1 FROM side_chat_creations WHERE child_agent_id = ?
 LIMIT 1`, id, id, id, id, id).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return id, nil
		}
		if err != nil {
			return "", fmt.Errorf("state: check agent_id collision: %w", err)
		}
	}
	return "", errors.New("state: could not mint unique agent_id after 10 tries")
}

// ReadAgent returns one agent by id.
func (s *Store) ReadAgent(id string) (Agent, error) {
	var a Agent
	var createdAt string
	err := s.db.QueryRow(`
SELECT agent_id, name, role, project, backend, model, effort, fast, interface, created_at, grp, archived
FROM agents
WHERE agent_id = ?`, id).Scan(
		&a.AgentID, &a.Name, &a.Role, &a.Project, &a.Backend, &a.Model, &a.Effort, &a.Fast,
		&a.Interface, &createdAt, &a.Group, &a.Archived,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	if err != nil {
		return Agent{}, fmt.Errorf("state: read agent: %w", err)
	}
	a.CreatedAt, err = parseTime(createdAt)
	if err != nil {
		return Agent{}, wrapTimeErr("agent.created_at", err)
	}
	return a, nil
}

// WriteAgent inserts or updates an agent.
func (s *Store) WriteAgent(a Agent) error {
	return writeAgent(s.db, a)
}

func writeAgent(db statusExecer, a Agent) error {
	_, err := db.Exec(`
INSERT INTO agents(agent_id, name, role, project, backend, model, effort, fast, interface, created_at, grp, archived)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(agent_id) DO UPDATE SET
    name = excluded.name,
    role = excluded.role,
    project = excluded.project,
    backend = excluded.backend,
    model = excluded.model,
	 effort = excluded.effort,
	 fast = excluded.fast,
    interface = excluded.interface,
    created_at = excluded.created_at,
    grp = excluded.grp,
    archived = excluded.archived`,
		a.AgentID, a.Name, a.Role, a.Project, a.Backend, a.Model, a.Effort, a.Fast, a.Interface,
		formatTime(a.CreatedAt), a.Group, a.Archived,
	)
	if err != nil {
		return fmt.Errorf("state: write agent: %w", err)
	}
	return nil
}

// RenameAgent changes only the name, including during a provider handshake.
func (s *Store) RenameAgent(id, name string) error {
	result, err := s.db.Exec(`UPDATE agents SET name = ? WHERE agent_id = ?`, name, id)
	if err != nil {
		return fmt.Errorf("state: write agent: %w", err)
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	return nil
}

// WriteAgentRuntimeIdentity changes the runtime selection without overwriting
// independently edited identity fields.
func (s *Store) WriteAgentRuntimeIdentity(a Agent) error {
	return writeAgentRuntimeIdentity(s.db, a)
}

func writeAgentRuntimeIdentity(db statusExecer, a Agent) error {
	result, err := db.Exec(`UPDATE agents SET backend = ?, model = ?, effort = ?, fast = ?, interface = ? WHERE agent_id = ?`,
		a.Backend, a.Model, a.Effort, a.Fast, a.Interface, a.AgentID)
	if err != nil {
		return fmt.Errorf("state: write agent: %w", err)
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateAgentSessionSettings commits a live session-setting change to identity,
// the frozen session snapshot, and the running row's fast-mode advertisement in
// one transaction, so resume, the archive, and the chat header can never observe
// a half-applied change (INV §15).
func (s *Store) UpdateAgentSessionSettings(agentID, effort string, fast, fastAvailable bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("state: begin session settings: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.Exec(`UPDATE agents SET effort = ?, fast = ? WHERE agent_id = ?`, effort, fast, agentID)
	if err != nil {
		return fmt.Errorf("state: update agent settings: %w", err)
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`UPDATE sessions SET effort = ?, fast = ? WHERE agent_id = ?`, effort, fast, agentID); err != nil {
		return fmt.Errorf("state: update session settings: %w", err)
	}
	// Absent when the agent is not running, which is not an error: the header
	// renders a stopped agent's settings as static text.
	if _, err := tx.Exec(`UPDATE running SET fast_available = ? WHERE agent_id = ?`, fastAvailable, agentID); err != nil {
		return fmt.Errorf("state: update session advertisement: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("state: commit session settings: %w", err)
	}
	return nil
}

// ErrGenerationReplaced reports that a live observation's generation no longer
// owns the agent's running row.
var ErrGenerationReplaced = errors.New("state: generation replaced")

// RecordProviderModel commits a model the provider moved a live session to
// (FS-03.R124, TS-04.R118): identity, the frozen session snapshot and its
// execution contract change together unless a different generation now owns
// the running row, so the header, quota selection and next resume agree
// (INV §15). A stopped agent still records what its last generation ran.
func (s *Store) RecordProviderModel(agentID, generation, model, effort string, fast bool, contract ExecutionContract) error {
	encoded, err := EncodeExecutionContract(&contract)
	if err != nil {
		return fmt.Errorf("state: encode execution contract: %w", err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("state: begin provider model: %w", err)
	}
	defer tx.Rollback()
	var current string
	switch err := tx.QueryRow(`SELECT generation FROM running WHERE agent_id = ?`, agentID).Scan(&current); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return fmt.Errorf("state: read running generation: %w", err)
	case current != generation:
		return ErrGenerationReplaced
	}
	if _, err := tx.Exec(`UPDATE agents SET model = ?, effort = ?, fast = ? WHERE agent_id = ?`, model, effort, fast, agentID); err != nil {
		return fmt.Errorf("state: record provider model: %w", err)
	}
	if _, err := tx.Exec(`UPDATE sessions SET model = ?, effort = ?, fast = ?, execution_contract_json = ? WHERE agent_id = ?`,
		model, effort, fast, encoded, agentID); err != nil {
		return fmt.Errorf("state: record provider model session: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("state: commit provider model: %w", err)
	}
	return nil
}

// RestoreSwitchSource puts back the runtime selection and the native
// conversation a failed Switch target may have replaced, in one transaction:
// Resume and startup recovery pair the identity's backend with the snapshot's
// native session, so neither may be restored without the other (INV §15).
// Frozen launch fields a Switch never changes are left alone.
func (s *Store) RestoreSwitchSource(a Agent, snap SessionSnapshot) error {
	launchConfig := "{}"
	if len(snap.LaunchConfig) > 0 {
		launchConfig = string(snap.LaunchConfig)
	}
	contract, err := EncodeExecutionContract(snap.ExecutionContract)
	if err != nil {
		return fmt.Errorf("state: encode execution contract: %w", err)
	}
	capabilities, err := json.Marshal(snap.RuntimeCapabilities)
	if err != nil {
		return fmt.Errorf("state: encode runtime capabilities: %w", err)
	}
	used, size := contextCountsColumns(snap.LastContext)
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("state: begin switch restore: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.Exec(`UPDATE agents SET backend = ?, model = ?, effort = ?, fast = ?, interface = ? WHERE agent_id = ?`,
		a.Backend, a.Model, a.Effort, a.Fast, a.Interface, a.AgentID)
	if err != nil {
		return fmt.Errorf("state: restore agent selection: %w", err)
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`
UPDATE sessions SET backend = ?, model = ?, effort = ?, fast = ?, interface = ?, history_primer = ?,
    launch_config_json = ?, execution_contract_json = ?, runtime_capabilities_json = ?,
    last_session_id = ?, last_context_pct = ?, last_context_used = ?, last_context_size = ?, terminal_driver = ?
WHERE agent_id = ?`,
		snap.Backend, snap.Model, snap.Effort, snap.Fast, snap.Interface, snap.HistoryPrimer,
		launchConfig, contract, string(capabilities),
		snap.LastSessionID, snap.LastContextPct, used, size, snap.TerminalDriver, a.AgentID); err != nil {
		return fmt.Errorf("state: restore session snapshot: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("state: commit switch restore: %w", err)
	}
	return nil
}

// ListAgents returns agents ordered by created_at.
func (s *Store) ListAgents() ([]Agent, error) {
	rows, err := s.db.Query(`
SELECT agent_id, name, role, project, backend, model, effort, fast, interface, created_at, grp, archived
FROM agents
ORDER BY created_at, agent_id`)
	if err != nil {
		return nil, fmt.Errorf("state: list agents: %w", err)
	}
	defer rows.Close()

	out := []Agent{}
	for rows.Next() {
		var a Agent
		var createdAt string
		if err := rows.Scan(
			&a.AgentID, &a.Name, &a.Role, &a.Project, &a.Backend, &a.Model, &a.Effort, &a.Fast,
			&a.Interface, &createdAt, &a.Group, &a.Archived,
		); err != nil {
			return nil, fmt.Errorf("state: scan agent: %w", err)
		}
		a.CreatedAt, err = parseTime(createdAt)
		if err != nil {
			return nil, wrapTimeErr("agent.created_at", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate agents: %w", err)
	}
	return out, nil
}

// AgentsWithoutSession returns identities left before a launch persisted its snapshot.
func (s *Store) AgentsWithoutSession() ([]string, error) {
	rows, err := s.db.Query(`SELECT agent_id FROM agents WHERE NOT EXISTS
		(SELECT 1 FROM sessions WHERE sessions.agent_id = agents.agent_id) ORDER BY agent_id`)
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

// RestoreInterruptedSwitches restores a stopped agent's native selection when
// a Switch committed the target identity but crashed before writing its
// session. An interface-only Switch can legitimately differ from the snapshot.
func (s *Store) RestoreInterruptedSwitches() error {
	_, err := s.db.Exec(`
UPDATE agents AS a
SET (backend, model, effort, fast, interface) =
    (SELECT backend, model, effort, fast, interface FROM sessions WHERE agent_id = a.agent_id)
WHERE NOT EXISTS (SELECT 1 FROM running WHERE agent_id = a.agent_id)
  AND NOT EXISTS (SELECT 1 FROM terminal_switches WHERE agent_id = a.agent_id)
  AND EXISTS (SELECT 1 FROM sessions WHERE agent_id = a.agent_id AND backend <> a.backend)`)
	return err
}

// ArchivedAgentCounts returns one aggregate row per project. Archive group
// listing uses this bounded projection instead of loading every durable agent
// identity merely to count archived members.
func (s *Store) ArchivedAgentCounts() (map[string]int, error) {
	rows, err := s.history.Query(`
SELECT project, COUNT(*)
FROM agents
WHERE archived = 1
GROUP BY project`)
	if err != nil {
		return nil, fmt.Errorf("state: count archived agents by project: %w", err)
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var project string
		var count int
		if err := rows.Scan(&project, &count); err != nil {
			return nil, fmt.Errorf("state: scan archived project count: %w", err)
		}
		counts[project] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate archived project counts: %w", err)
	}
	return counts, nil
}

// SetAgentsArchived updates every requested durable identity in one transaction.
// Callers stop all running agents before marking them archived.
func (s *Store) SetAgentsArchived(ids []string, archived bool) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("state: begin archive update: %w", err)
	}
	defer tx.Rollback()
	for _, id := range ids {
		if err := checkSideChatArchive(tx, id, archived); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE agents SET archived = ? WHERE agent_id = ?`, archived, id); err != nil {
			return fmt.Errorf("state: update agent archive: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("state: commit archive update: %w", err)
	}
	return nil
}

// ErrGroupMembersChanged reports that a project group's active membership no
// longer matches the set a rename selected.
var ErrGroupMembersChanged = errors.New("state: group membership changed")

// RenameProjectGroup relabels one project group's active members in one
// transaction. It rechecks inside that transaction that the members of group
// are exactly ids, so a concurrent rename or a member joining or leaving after
// selection changes nothing and returns ErrGroupMembersChanged (TS-03.R98).
// ids must be sorted.
func (s *Store) RenameProjectGroup(project, group string, ids []string, to string, stageOrder func(destinationExists bool) (string, error)) error {
	if len(ids) == 0 {
		return ErrGroupMembersChanged
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("state: begin group update: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT agent_id, grp FROM agents WHERE project = ? AND archived = 0 ORDER BY agent_id`, project)
	if err != nil {
		return fmt.Errorf("state: read group members: %w", err)
	}
	var current []string
	destinationExists := false
	for rows.Next() {
		var id, grp string
		if err := rows.Scan(&id, &grp); err != nil {
			rows.Close()
			return fmt.Errorf("state: scan group member: %w", err)
		}
		switch strings.TrimSpace(grp) {
		case group:
			current = append(current, id)
		case to:
			destinationExists = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("state: iterate group members: %w", err)
	}
	rows.Close()
	if !slices.Equal(current, ids) {
		return ErrGroupMembersChanged
	}
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE agents SET grp = ? WHERE agent_id = ?`, to, id); err != nil {
			return fmt.Errorf("state: update agent group: %w", err)
		}
		if err := moveSideChatChildren(tx, id, to); err != nil {
			return err
		}
	}
	token, err := stageOrder(destinationExists)
	if err != nil {
		return err
	}
	if token != "" {
		if _, err := tx.Exec(`INSERT INTO project_group_rename_receipts(project, token) VALUES (?, ?)
ON CONFLICT(project) DO UPDATE SET token = excluded.token`, project, token); err != nil {
			return fmt.Errorf("state: record group order rename: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("state: commit group update: %w", err)
	}
	return nil
}

// CommittedGroupOrder reports whether membership and the staged order committed.
func (s *Store) CommittedGroupOrder(project, token string) (bool, error) {
	var committed bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM project_group_rename_receipts WHERE project = ? AND token = ?)`, project, token).Scan(&committed)
	return committed, err
}

// RestoreAgentArchiveStates compensates a failed cross-store project archive
// with each agent's exact pre-transition flag, rather than assuming every
// project member was active before the attempt.
func (s *Store) RestoreAgentArchiveStates(states map[string]bool) error {
	if len(states) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("state: begin archive compensation: %w", err)
	}
	defer tx.Rollback()
	for id, archived := range states {
		if _, err := tx.Exec(`UPDATE agents SET archived = ? WHERE agent_id = ?`, archived, id); err != nil {
			return fmt.Errorf("state: restore agent archive state: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("state: commit archive compensation: %w", err)
	}
	return nil
}

// DeleteAgent removes conversation-owned attachment bytes, then deletes the
// agent and cascades dependent state rows. The durable identity stays until
// byte cleanup succeeds, so a failed cleanup remains owned and retryable.
// An unresolved exact quota-check cleanup reference refuses deletion: the
// cascade would drop the only record of that provider session (TS-02.R50).
func (s *Store) DeleteAgent(id string) error {
	pending := func() error {
		var quota, question bool
		if err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM quota_intents WHERE agent_id = ? AND check_session <> ''),
EXISTS (SELECT 1 FROM attachment_receipts WHERE agent_id = ? AND question_id IS NOT NULL AND question_dispatch_owner IS NOT NULL)`, id, id).
			Scan(&quota, &question); err != nil {
			return fmt.Errorf("state: read conversation cleanup: %w", err)
		}
		if quota {
			return ErrQuotaCleanupPending
		}
		if question {
			return ErrQuestionCleanupPending
		}
		return nil
	}
	if err := pending(); err != nil {
		return err
	}
	if s.home != "" {
		if err := attachment.New(s.home).DeleteConversation(id); err != nil {
			return fmt.Errorf("state: remove deleted conversation attachments: %w", err)
		}
	}
	// The guard repeats in the delete itself so a session recorded meanwhile
	// keeps its owner.
	res, err := s.db.Exec(`DELETE FROM agents WHERE agent_id = ?
AND NOT EXISTS (SELECT 1 FROM quota_intents WHERE agent_id = ? AND check_session <> '')
AND NOT EXISTS (SELECT 1 FROM attachment_receipts WHERE agent_id = ? AND question_id IS NOT NULL AND question_dispatch_owner IS NOT NULL)`, id, id, id)
	if err != nil {
		return fmt.Errorf("state: delete agent: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return pending()
	}
	return nil
}
