package state

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// StatePublisher receives effective-state updates from Manager. Subphase 2.3
// wires this to the SSE bus; tests and 2.1 use a stub implementation.
type StatePublisher interface {
	PublishStateUpdate(AgentStateUpdate)
}

// Manager serializes state mutations and emits dashboard-ready AgentState
// updates after each committed change.
type Manager struct {
	store     *Store
	publisher StatePublisher

	writeMu sync.Mutex
	knownMu sync.Mutex
	known   map[string]bool

	// subscriptionQuota resolves an agent's in-memory backend-scope quota
	// snapshot at projection time (TS-03.R85); nil projects none.
	subscriptionQuota func(agentID, backend string) *SubscriptionQuota
	historyActions    func(*AgentState, string)
}

func (m *Manager) SetHistoryActions(fn func(*AgentState, string)) {
	m.historyActions = fn
}

// SetSubscriptionQuotaProvider installs the scope snapshot lookup recompute
// projects for every agent, running or stopped. Set before serving.
func (m *Manager) SetSubscriptionQuotaProvider(fn func(agentID, backend string) *SubscriptionQuota) {
	m.subscriptionQuota = fn
}

// SubscriptionQuota serves agent reads and live state from the same passive
// projection. Resolving a snapshot makes no provider call.
func (m *Manager) SubscriptionQuota(agentID, backend string) *SubscriptionQuota {
	if m.subscriptionQuota == nil {
		return nil
	}
	return m.subscriptionQuota(agentID, backend)
}

var errNoStateChange = errors.New("state: no state change")

// NewManager wraps an opened Store. publisher may be nil.
func NewManager(store *Store, publisher StatePublisher) *Manager {
	return &Manager{
		store:     store,
		publisher: publisher,
		known:     map[string]bool{},
	}
}

// Store returns the underlying typed SQLite store for existing callers.
func (m *Manager) Store() *Store {
	if m == nil {
		return nil
	}
	return m.store
}

// Start scans all known identities and publishes their effective state.
func (m *Manager) Start() error {
	if m == nil || m.store == nil {
		return errors.New("state: manager has no store")
	}
	rows, err := m.store.db.Query(`SELECT agent_id FROM agents ORDER BY created_at, agent_id`)
	if err != nil {
		return fmt.Errorf("state: manager startup scan: %w", err)
	}
	defer rows.Close()

	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("state: manager startup scan row: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("state: manager startup scan close: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("state: manager startup scan rows: %w", err)
	}
	for _, id := range ids {
		if _, err := m.Touch(id); err != nil {
			return err
		}
	}
	return nil
}

// Touch recomputes and publishes the current effective state for agentID.
func (m *Manager) Touch(agentID string) (AgentStateUpdate, error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	return m.recomputeAndPublish(agentID)
}

// TouchSent publishes the transient outbound pulse with the current state under
// the same lock as other publications, so it cannot replay an older status.
func (m *Manager) TouchSent(agentID string) (AgentStateUpdate, error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	return m.recomputeAndPublishSent(agentID, time.Now().UTC().Format(time.RFC3339))
}

// ApplyHook validates a per-launch token, applies one lifecycle/status update,
// and publishes the recomputed AgentState.
func (m *Manager) ApplyHook(token string, payload HookPayload) (AgentStateUpdate, error) {
	if strings.TrimSpace(token) == "" {
		return AgentStateUpdate{}, fmt.Errorf("%w: missing token", ErrTokenMismatch)
	}
	if err := validateHookPayload(payload); err != nil {
		return AgentStateUpdate{}, err
	}
	now := timeNow()
	return m.apply(payload.AgentID, func(tx *sql.Tx) error {
		if err := hookAgentExists(tx, payload.AgentID); err != nil {
			return err
		}
		current, err := hookRunning(tx, payload.AgentID)
		if err != nil {
			return err
		}
		if current.HookToken == "" || current.HookToken != token {
			return ErrTokenMismatch
		}

		switch payload.Event {
		case "running":
			pid := payload.PID
			if pid == 0 {
				pid = current.PID
			}
			sessionID := payload.SessionID
			if sessionID == "" {
				sessionID = current.SessionID
			}
			_, err := tx.Exec(`
INSERT INTO running(agent_id, pid, session_id, interface, tty, hook_token, started_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(agent_id) DO UPDATE SET
    pid = excluded.pid,
    session_id = excluded.session_id,
    interface = excluded.interface,
    tty = excluded.tty,
    hook_token = excluded.hook_token,
    started_at = excluded.started_at,
    boot_id = CASE WHEN running.pid = excluded.pid THEN running.boot_id ELSE '' END,
    start_ticks = CASE WHEN running.pid = excluded.pid THEN running.start_ticks ELSE 0 END,
    process_birth_us = CASE WHEN running.pid = excluded.pid THEN running.process_birth_us ELSE 0 END`,
				payload.AgentID, pid, sessionID, current.Interface, current.TTY, current.HookToken, formatTime(now),
			)
			if err != nil {
				return fmt.Errorf("state: apply running hook: %w", err)
			}
		case "status":
			return applyStatusHook(tx, payload, now)
		case "stopped":
			if _, err := tx.Exec(`DELETE FROM running WHERE agent_id = ?`, payload.AgentID); err != nil {
				return fmt.Errorf("state: apply stopped hook: %w", err)
			}
		case "SessionStart":
			// A terminal CLI's SessionStart hook refreshes the running row's
			// session_id/tty (if the CLI exposed them) before applying the idle
			// status (techspec §4.2, §4.4). The running row itself already exists
			// (the runtime wrote it at launch with the live hook token).
			// A preparing Edit candidate publishes neither its session nor
			// its status until the commit (TS-01.R51).
			var preparing int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM edit_transitions WHERE agent_id = ? AND phase = 'preparing'`,
				payload.AgentID).Scan(&preparing); err != nil {
				return fmt.Errorf("state: read edit phase: %w", err)
			}
			if preparing > 0 {
				return errNoStateChange
			}
			if err := refreshRunningFromHook(tx, payload, current); err != nil {
				return err
			}
			return applyStatusHook(tx, payload, now)
		case "UserPromptSubmit":
			// A terminal agent's UserPromptSubmit marks a new turn boundary. The
			// chat runtime resets the messaging budget at each turn (ChatRuntime.
			// SendPrompt/StartActivation); the terminal runtime has no such call, so
			// without resetting here a terminal agent rides the implicit
			// t_000000000000 budget row forever and locks out with
			// message_budget_exceeded after MessageBudgetPerTurn lifetime actions.
			// Gate on the terminal interface: chat agents self-suppress these hooks
			// and own their own turn budget, so they must not be reset from here.
			if current.Interface == "terminal" {
				if err := resetTurnBudgetTx(tx, payload.AgentID, terminalTurnID(now), TurnOrigin{}); err != nil {
					return err
				}
			}
			return applyStatusHook(tx, payload, now)
		case "PreToolUse", "PostToolUse", "Stop":
			// Lifecycle hooks from a terminal agent are pure status producers
			// (§4.3). They never clear the running row — Stop fires at the END OF
			// EACH TURN, not on CLI exit; the running row is cleared by the
			// runtime's Stop / the liveness sweep / the explicit "stopped" event.
			return applyStatusHook(tx, payload, now)
		}
		return nil
	})
}

// StaleCorrectionCandidates returns the agents ApplyStaleCorrection could
// change at staleBefore: a running row and no status newer than staleBefore.
// The periodic sweep reads only their transcripts, so stopped or archived
// history is not replayed every interval (INV §16); apply rechecks each one.
func (m *Manager) StaleCorrectionCandidates(staleBefore time.Time) (map[string]bool, error) {
	if m == nil || m.store == nil {
		return nil, errors.New("state: manager has no store")
	}
	rows, err := m.store.db.Query(`
SELECT r.agent_id
FROM running r
JOIN agents a ON a.agent_id = r.agent_id
LEFT JOIN status s ON s.agent_id = r.agent_id
WHERE s.updated_at IS NULL OR s.updated_at < ?`, staleBefore.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("state: stale correction candidates: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("state: stale correction candidate row: %w", err)
		}
		out[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: stale correction candidates: %w", err)
	}
	return out, nil
}

// ApplyStaleCorrection applies a conservative status detail update for a live
// agent only when the current status row predates staleBefore.
func (m *Manager) ApplyStaleCorrection(agentID, detail string, staleBefore time.Time) (AgentStateUpdate, bool, error) {
	if strings.TrimSpace(agentID) == "" {
		return AgentStateUpdate{}, false, fmt.Errorf("%w: agent_id is required", ErrInvalidHook)
	}
	applied := false
	update, err := m.apply(agentID, func(tx *sql.Tx) error {
		if err := hookAgentExists(tx, agentID); err != nil {
			return err
		}
		if _, err := hookRunning(tx, agentID); err != nil {
			if errors.Is(err, ErrTokenMismatch) {
				return ErrNotFound
			}
			return err
		}

		var curState, curDetail, curTrace string
		var curBusy sql.NullString
		var curPct sql.NullFloat64
		var curUpdated sql.NullInt64
		err := tx.QueryRow(`
SELECT state, detail, last_trace, busy_since, context_pct, updated_at
FROM status
WHERE agent_id = ?`, agentID).Scan(&curState, &curDetail, &curTrace, &curBusy, &curPct, &curUpdated)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("state: stale correction read status: %w", err)
		}
		if curUpdated.Valid && curUpdated.Int64 >= staleBefore.UnixMilli() {
			return errNoStateChange
		}
		if curState == "" {
			curState = "idle"
		}
		if strings.TrimSpace(detail) != "" {
			// Clamp at the boundary: the caller derives this from a transcript,
			// so an unbounded value must never reach the status row.
			curDetail = clipRunes(detail, statusDetailLimit)
		}
		contextPct := 0.0
		if curPct.Valid {
			contextPct = curPct.Float64
		}
		var busySince any
		if curBusy.Valid {
			busySince = curBusy.String
		}
		updatedAt := timeNow().UnixMilli()
		_, err = tx.Exec(`
INSERT INTO status(agent_id, state, detail, last_trace, busy_since, context_pct, updated_at, state_since)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(agent_id) DO UPDATE SET
    state = excluded.state,
    detail = excluded.detail,
    last_trace = excluded.last_trace,
    busy_since = excluded.busy_since,
    context_pct = excluded.context_pct,
    `+keepStateSince+`,
    updated_at = excluded.updated_at`,
			agentID, curState, curDetail, curTrace, busySince, contextPct, updatedAt, updatedAt,
		)
		if err != nil {
			return fmt.Errorf("state: apply stale correction: %w", err)
		}
		applied = true
		return nil
	})
	if err != nil {
		return AgentStateUpdate{}, false, err
	}
	return update, applied, nil
}

// statusDetailLimit bounds a status detail written by the stale-correction sweep.
const statusDetailLimit = 120

// clipRunes truncates s to at most n runes without splitting a multi-byte rune.
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func (m *Manager) apply(agentID string, mutate func(*sql.Tx) error) (AgentStateUpdate, error) {
	if m == nil || m.store == nil {
		return AgentStateUpdate{}, errors.New("state: manager has no store")
	}
	m.writeMu.Lock()
	defer m.writeMu.Unlock()

	tx, err := m.store.db.Begin()
	if err != nil {
		return AgentStateUpdate{}, fmt.Errorf("state: begin apply: %w", err)
	}
	if err := mutate(tx); err != nil {
		_ = tx.Rollback()
		if errors.Is(err, errNoStateChange) {
			return AgentStateUpdate{}, nil
		}
		return AgentStateUpdate{}, err
	}
	if err := tx.Commit(); err != nil {
		return AgentStateUpdate{}, fmt.Errorf("state: commit apply: %w", err)
	}
	return m.recomputeAndPublish(agentID)
}

func validateHookPayload(payload HookPayload) error {
	if strings.TrimSpace(payload.AgentID) == "" {
		return fmt.Errorf("%w: agent_id is required", ErrInvalidHook)
	}
	switch payload.Event {
	case "running":
		if payload.PID < 0 {
			return fmt.Errorf("%w: pid must be positive", ErrInvalidHook)
		}
	case "status", "SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop":
		// "status" is the runtime-internal event; the rest are the terminal CLI
		// lifecycle events (techspec §4.2). All carry an explicit state.
		switch payload.State {
		case "busy", "idle", "waiting_input", "done", "error":
		default:
			return fmt.Errorf("%w: invalid state", ErrInvalidHook)
		}
	case "stopped":
	default:
		return fmt.Errorf("%w: invalid event", ErrInvalidHook)
	}
	if payload.ContextPct != nil && (*payload.ContextPct < 0 || *payload.ContextPct > 1) {
		return fmt.Errorf("%w: context_pct out of range", ErrInvalidHook)
	}
	return nil
}

func hookAgentExists(tx *sql.Tx, agentID string) error {
	var exists int
	err := tx.QueryRow(`SELECT 1 FROM agents WHERE agent_id = ?`, agentID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("state: hook read agent: %w", err)
	}
	return nil
}

func hookRunning(tx *sql.Tx, agentID string) (RunningEntry, error) {
	var r RunningEntry
	var startedAt string
	err := tx.QueryRow(`
SELECT agent_id, pid, session_id, interface, tty, hook_token, started_at
FROM running
WHERE agent_id = ?`, agentID).Scan(
		&r.AgentID, &r.PID, &r.SessionID, &r.Interface, &r.TTY, &r.HookToken, &startedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return RunningEntry{}, ErrTokenMismatch
	}
	if err != nil {
		return RunningEntry{}, fmt.Errorf("state: hook read running: %w", err)
	}
	started, err := parseTime(startedAt)
	if err != nil {
		return RunningEntry{}, wrapTimeErr("running.started_at", err)
	}
	r.StartedAt = started
	return r, nil
}

// refreshRunningFromHook updates the running row's session_id/tty from a
// SessionStart hook when the CLI exposes them, preserving everything else
// (pid/interface/token/started_at). A SessionStart that omits both is a no-op.
func refreshRunningFromHook(tx *sql.Tx, payload HookPayload, current RunningEntry) error {
	sessionID := current.SessionID
	if payload.SessionID != "" {
		sessionID = payload.SessionID
	}
	tty := current.TTY
	if payload.TTY != "" {
		tty = payload.TTY
	}
	// The token-bound running row is the current generation, so its native
	// conversation becomes durable here, before Stop or a crash can delete the
	// row (TS-02.R54, ASRB-1). An empty hook ID never replaces a known one.
	if payload.SessionID != "" {
		if _, err := tx.Exec(`UPDATE sessions SET last_session_id = ? WHERE agent_id = ?`,
			payload.SessionID, payload.AgentID); err != nil {
			return fmt.Errorf("state: persist hook session id: %w", err)
		}
	}
	if sessionID == current.SessionID && tty == current.TTY {
		return nil
	}
	_, err := tx.Exec(`UPDATE running SET session_id = ?, tty = ? WHERE agent_id = ?`,
		sessionID, tty, payload.AgentID)
	if err != nil {
		return fmt.Errorf("state: refresh running from hook: %w", err)
	}
	return nil
}

// terminalTurnID mints the turn_id for a terminal agent's turn boundary. The
// exact value only needs to differ from the prior turn so ResetTurnBudget starts
// a fresh window; a millisecond timestamp is monotonic across a session and
// distinct from the chat runtime's t_%012d counter ids.
func terminalTurnID(now time.Time) string {
	return fmt.Sprintf("t_%013d", now.UnixMilli())
}

func applyStatusHook(tx *sql.Tx, payload HookPayload, now time.Time) error {
	var curState string
	var curBusy sql.NullString
	var curPct sql.NullFloat64
	err := tx.QueryRow(`
SELECT state, busy_since, context_pct
FROM status
WHERE agent_id = ?`, payload.AgentID).Scan(&curState, &curBusy, &curPct)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("state: hook read status: %w", err)
	}

	var busySince any
	if payload.State == "busy" {
		if curState == "busy" && curBusy.Valid {
			busySince = curBusy.String
		} else {
			busySince = formatTime(now)
		}
	}
	contextPct := 0.0
	if curPct.Valid {
		contextPct = curPct.Float64
	}
	// A hook reports a percentage only, so a newer reading makes the exact pair
	// unknown rather than leaving stale counts beside it (TS-02.R39).
	clearCounts := payload.ContextPct != nil
	if clearCounts {
		contextPct = *payload.ContextPct
	}

	_, err = tx.Exec(`
INSERT INTO status(agent_id, state, detail, last_trace, busy_since, context_pct, updated_at, state_since)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(agent_id) DO UPDATE SET
    state = excluded.state,
    detail = excluded.detail,
    last_trace = excluded.last_trace,
    busy_since = excluded.busy_since,
    context_pct = excluded.context_pct,
    `+keepStateSince+`,
    context_used = CASE WHEN ? THEN NULL ELSE context_used END,
    context_size = CASE WHEN ? THEN NULL ELSE context_size END,
    updated_at = excluded.updated_at`,
		payload.AgentID, payload.State, payload.Detail, payload.LastTrace, busySince, contextPct, now.UnixMilli(), now.UnixMilli(),
		clearCounts, clearCounts,
	)
	if err != nil {
		return fmt.Errorf("state: apply status hook: %w", err)
	}
	return nil
}

func (m *Manager) recomputeAndPublish(agentID string) (AgentStateUpdate, error) {
	return m.recomputeAndPublishSent(agentID, "")
}

func (m *Manager) recomputeAndPublishSent(agentID, lastSentAt string) (AgentStateUpdate, error) {
	update, err := m.recompute(agentID)
	if err != nil {
		return AgentStateUpdate{}, err
	}
	if update.AgentID == "" {
		return AgentStateUpdate{}, nil
	}
	update.LastSentAt = lastSentAt
	if m.publisher != nil {
		m.publisher.PublishStateUpdate(update)
	}
	return update, nil
}

func (m *Manager) recompute(agentID string) (AgentStateUpdate, error) {
	now := timeNow().UnixMilli()
	row := m.store.db.QueryRow(`
SELECT
    a.agent_id, a.name, a.role, a.project, a.backend, a.model, a.effort, a.fast, a.interface, a.grp, a.created_at, a.archived,
    r.pid, r.session_id, r.tty, r.driver, r.started_at, r.generation, r.fast_available, r.steering_available,
    st.state, st.detail, st.last_trace, st.busy_since, st.context_pct, st.context_used, st.context_size, st.background_running, st.state_since,
    CASE WHEN ar.replied_at > ar.opened_at THEN ar.replied_at ELSE 0 END,
    s.runtime_capabilities_json, s.last_session_id, h.state, h.reason,
    ts.generation, ts.reason, sw.agent_id, s.terminal_driver,
    CASE WHEN EXISTS (
      SELECT 1 FROM attachment_receipts q WHERE q.agent_id=a.agent_id AND q.question_id IS NOT NULL
      AND q.question_native_session=COALESCE(r.session_id,s.last_session_id)
      AND q.question_dispatch_owner IS NOT NULL AND (q.delivery='unknown' OR r.agent_id IS NULL)
    ) THEN 'recovery_required'
    WHEN r.agent_id IS NOT NULL AND EXISTS (
      SELECT 1 FROM attachment_receipts q WHERE q.agent_id=a.agent_id AND q.question_id IS NOT NULL
      AND q.delivery IN ('claimed','writing')
    ) THEN 'sending' ELSE '' END,
    COALESCE(l.parent_agent_id,''), COALESCE(l.route,''), COALESCE(l.active,0),
    COALESCE(l.follow_enabled,0), COALESCE(l.link_version,0), COALESCE(l.parent_revision,0),
    COALESCE(l.covered_seq,0), COALESCE(l.source_seq,0)
FROM agents a
LEFT JOIN running r ON r.agent_id = a.agent_id
LEFT JOIN status st ON st.agent_id = a.agent_id
LEFT JOIN agent_replies ar ON ar.agent_id = a.agent_id
LEFT JOIN sessions s ON s.agent_id = a.agent_id
LEFT JOIN conversation_health h ON h.agent_id = a.agent_id
LEFT JOIN terminal_starts ts ON ts.agent_id = a.agent_id
LEFT JOIN terminal_switches sw ON sw.agent_id = a.agent_id
LEFT JOIN side_chat_links l ON l.child_agent_id = a.agent_id
WHERE a.agent_id = ?`, agentID)

	var out AgentState
	var link SideChatLink
	var pid sql.NullInt64
	var sessionID, tty, driver, startedAt, generation sql.NullString
	var fastAvailable, steeringAvailable sql.NullBool
	var state, detail, lastTrace, busySince sql.NullString
	var contextPct sql.NullFloat64
	var contextUsed, contextSize, backgroundRunning, stateSince, newReplyAt sql.NullInt64
	var capabilities, nativeSession, historyState, historyReason sql.NullString
	var startGeneration, startReason, switchPending, savedDriver sql.NullString
	err := row.Scan(
		&out.AgentID, &out.Name, &out.Role, &out.Project, &out.Backend, &out.Model, &out.Effort, &out.Fast,
		&out.Interface, &out.Group, &out.CreatedAt, &out.Archived,
		&pid, &sessionID, &tty, &driver, &startedAt, &generation, &fastAvailable, &steeringAvailable,
		&state, &detail, &lastTrace, &busySince, &contextPct, &contextUsed, &contextSize, &backgroundRunning, &stateSince, &newReplyAt,
		&capabilities, &nativeSession, &historyState, &historyReason,
		&startGeneration, &startReason, &switchPending, &savedDriver, &out.QuestionDispatch,
		&link.ParentAgentID, &link.Route, &link.Active, &link.FollowEnabled, &link.LinkVersion,
		&link.ParentRevision, &link.CoveredSeq, &link.SourceSeq,
	)
	if errors.Is(err, sql.ErrNoRows) {
		if !m.isKnown(agentID) {
			return AgentStateUpdate{}, nil
		}
		m.setKnown(agentID, false)
		return AgentStateUpdate{AgentState: AgentState{AgentID: agentID, UpdatedAt: now}, Removed: true}, nil
	}
	if err != nil {
		return AgentStateUpdate{}, fmt.Errorf("state: recompute agent: %w", err)
	}

	out.UpdatedAt = now
	if link.ParentAgentID != "" {
		link.ChildAgentID, link.Project = out.AgentID, out.Project
		out.SideChat = &link
	}
	out.State = "unknown"
	if pid.Valid {
		out.Running = true
		out.PID = int(pid.Int64)
		// A stopped generation's count is stale, so only a running row
		// projects it; stop needs no cleanup write (TS-02.R59).
		out.BackgroundRunning = int(backgroundRunning.Int64)
	}
	if sessionID.Valid {
		out.SessionID = sessionID.String
	}
	if tty.Valid {
		out.TTY = tty.String
	}
	if driver.Valid {
		out.Driver = driver.String
	}
	if startedAt.Valid {
		out.StartedAt = startedAt.String
	}
	out.Generation = generation.String
	// Absent only when there is no running row, which the header already renders
	// as static text; a live row always carries the decoded advertisement.
	out.FastAvailable = fastAvailable.Valid && fastAvailable.Bool
	// Absent without a running row, and false for an adapter that never advertised
	// the extension — both render no Steer control rather than a failing one.
	out.SteeringAvailable = steeringAvailable.Valid && steeringAvailable.Bool
	out.RuntimeCapabilities = DecodeRuntimeCapabilities(capabilities.String)
	// No row is legacy unknown: the field stays absent rather than "ok" (TS-03.R73).
	out.HistoryState = historyState.String
	if out.HistoryState == "degraded" {
		out.HistoryReason = historyReason.String
	}
	out.AttachmentCapabilities = AttachmentCapabilitiesFor(out.Interface, out.RuntimeCapabilities)
	out.TerminalDriver = savedDriver.String
	switch {
	case startGeneration.Valid && !pid.Valid:
		reason := startReason.String
		if reason == "" {
			reason = "Terminal startup cleanup is pending. Use Stop to retry."
		}
		out.TerminalRecovery = &TerminalRecovery{Phase: "startup", Reason: reason}
	case switchPending.Valid && !pid.Valid:
		out.TerminalRecovery = &TerminalRecovery{Phase: "switch", Reason: "Terminal switch recovery is pending. Use Stop to restore the original conversation."}
	}
	if state.Valid && state.String != "" {
		out.State = state.String
	}
	if detail.Valid {
		out.Detail = detail.String
	}
	if lastTrace.Valid {
		out.LastTrace = lastTrace.String
	}
	if busySince.Valid {
		out.BusySince = busySince.String
	}
	out.StateSince, out.NewReplyAt = stateSince.Int64, newReplyAt.Int64
	if contextPct.Valid {
		out.ContextPct = contextPct.Float64
	}
	out.ContextCounts = contextCountsFromColumns(contextUsed, contextSize)
	if unread, err := m.store.UnreadCount(agentID); err == nil {
		out.UnreadMessages = unread
	}
	if association, err := m.store.PipelineAssociationForAgent(agentID); err == nil {
		out.Pipeline = association
	}
	if out.Task, err = m.store.CardTaskForAgent(agentID); err != nil {
		return AgentStateUpdate{}, err
	}
	workspace, err := m.store.PipelineWorkspaceForAgent(agentID)
	if err != nil {
		return AgentStateUpdate{}, err
	}
	out.Workspace = workspace
	quota, err := m.store.QuotaProjection(agentID)
	if err != nil {
		return AgentStateUpdate{}, err
	}
	out.Quota = quota
	out.SubscriptionQuota = m.SubscriptionQuota(out.AgentID, out.Backend)

	m.setKnown(agentID, true)
	out.Clone = CloneAvailability(out.Interface, out.Archived, out.RuntimeCapabilities, nativeSession.String, CloneBusyState(out.State))
	if out.HistoryRevision, err = m.store.HistoryRevision(agentID); err != nil {
		return AgentStateUpdate{}, err
	}
	open, err := m.store.OpenEdit(agentID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return AgentStateUpdate{}, err
	}
	if err == nil {
		out.EditOperation = &EditOperation{RequestID: open.RequestID, Phase: open.Phase, Reason: open.Reason}
		// A sent rewind blocks Clone and Fork from here until read-back (TS-04.R127).
		if open.Phase == EditRewinding {
			out.Clone = CloneAffordance{Reason: EditReasonRewinding}
		}
	}
	out.Edit = EditAvailability(out, nativeSession.String, out.EditOperation != nil)
	if m.historyActions != nil {
		m.historyActions(&out, nativeSession.String)
	}
	if out.EditRecovery, err = m.store.EditRecovery(agentID); err != nil {
		return AgentStateUpdate{}, err
	}
	return AgentStateUpdate{AgentState: out}, nil
}

func (m *Manager) isKnown(agentID string) bool {
	m.knownMu.Lock()
	defer m.knownMu.Unlock()
	return m.known[agentID]
}

func (m *Manager) setKnown(agentID string, known bool) {
	m.knownMu.Lock()
	defer m.knownMu.Unlock()
	if known {
		m.known[agentID] = true
		return
	}
	delete(m.known, agentID)
}
