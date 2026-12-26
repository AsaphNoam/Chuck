package state

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxQuotaOwnerBytes = 1024
const MaxQuotaDueBatch = 8

// QuotaResetBuffer separates a provider reset from its continuation so a retry
// never lands inside the rounded reset minute (FS-01.R48, TS-10.R45).
const QuotaResetBuffer = 60 * time.Second

const (
	QuotaDisabled       = "disabled"
	QuotaUnknownReset   = "unknown_reset"
	QuotaScheduled      = "scheduled"
	QuotaDeferred       = "deferred"
	QuotaClaimed        = "claimed"
	QuotaContinued      = "continued"
	QuotaCancelled      = "cancelled"
	QuotaNeedsAttention = "needs_attention"
)

var (
	ErrQuotaConflict = errors.New("state: quota episode conflict")
	ErrQuotaOwner    = errors.New("state: invalid quota owner")
	// ErrQuotaCleanupPending refuses deleting a conversation that still owns
	// an unresolved exact quota-check cleanup reference.
	ErrQuotaCleanupPending = errors.New("state: quota check cleanup pending")
)

// QuotaOwner is a closed reference to work that already exists. Fields are
// mutually constrained by Kind; this descriptor never copies owner payload.
type QuotaOwner struct {
	Kind      string `json:"kind"`
	TaskID    string `json:"task_id,omitempty"`
	RunID     string `json:"run_id,omitempty"`
	RoomID    string `json:"room_id,omitempty"`
	AttemptID string `json:"attempt_id,omitempty"`
	Turn      string `json:"turn,omitempty"`
}

const (
	QuotaActionContinue = "continue"
	QuotaActionCheck    = "check"

	// MaxQuotaChecks bounds isolated checks per recovery chain; QuotaCheckInterval
	// separates them (FS-01.R49).
	MaxQuotaChecks     = 6
	QuotaCheckInterval = time.Hour
)

type QuotaObservation struct {
	AgentID          string
	EpisodeID        string
	SourceGeneration string
	ExecutingTurn    string
	Owner            QuotaOwner
	ObservedAt       time.Time
	ResetAt          *time.Time
	DueAt            *time.Time
	ResetSource      string // "", structured, text or snapshot (TS-04.R111)
	State            string // disabled, unknown_reset, or scheduled
	// Check asks an unknown_reset observation to schedule the chain's next
	// isolated check when allowance remains (TS-10.R45).
	Check bool
	// SourceRequestIDs are the exact input receipts the interrupted prompt
	// carried; they bind to the episode's chain (FS-01.R42).
	SourceRequestIDs     []string
	AntigravitySelection AntigravityQuotaSelection
}

// AntigravityQuotaSelection records the independently qualified operation
// and a digest of its non-secret provider-backed selection evidence.
type AntigravityQuotaSelection string

const (
	AntigravityQuotaKnownReset    = "known_reset"
	AntigravityQuotaIsolatedCheck = "isolated_check"
)

func (s AntigravityQuotaSelection) Route() string {
	route, digest, found := strings.Cut(string(s), ":")
	if !found || (route != AntigravityQuotaKnownReset && route != AntigravityQuotaIsolatedCheck) || len(digest) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return ""
	}
	return route
}

type QuotaIntent struct {
	AgentID             string     `json:"agent_id"`
	EpisodeID           string     `json:"episode_id"`
	Revision            int64      `json:"revision"`
	SourceGeneration    string     `json:"source_generation"`
	ExecutingTurn       string     `json:"executing_turn"`
	Owner               QuotaOwner `json:"owner"`
	ObservedAt          time.Time  `json:"observed_at"`
	ResetAt             *time.Time `json:"reset_at,omitempty"`
	DueAt               *time.Time `json:"due_at,omitempty"`
	State               string     `json:"state"`
	ReasonCode          string     `json:"reason_code,omitempty"`
	AttemptToken        string     `json:"attempt_token,omitempty"`
	ProviderStarted     bool       `json:"provider_started"`
	ContinuedGeneration string     `json:"continued_generation,omitempty"`
	ContinuedTurn       string     `json:"continued_turn,omitempty"`
	NoticeKey           string     `json:"notice_key,omitempty"`
	NoticeConfirmed     bool       `json:"notice_confirmed"`
	SuccessConfirmed    bool       `json:"success_confirmed"`
	ManualGeneration    string     `json:"manual_generation,omitempty"`
	ManualTurn          string     `json:"manual_turn,omitempty"`
	UpdatedAt           time.Time  `json:"updated_at"`
	// The recovery chain survives renewed quota from its own admitted
	// continuation; checks_started is its allowance (TS-02.R50).
	ChainID                     string                    `json:"chain_id"`
	NextAction                  string                    `json:"next_action"`
	ChecksStarted               int                       `json:"checks_started"`
	ResetSource                 string                    `json:"reset_source,omitempty"`
	CheckStarted                bool                      `json:"check_started"`
	CheckReady                  bool                      `json:"check_ready"`
	CheckBackend                string                    `json:"check_backend,omitempty"`
	CheckSession                string                    `json:"check_session,omitempty"`
	AntigravitySelection        AntigravityQuotaSelection `json:"-"`
	AntigravityCheckedSelection AntigravityQuotaSelection `json:"-"`
}

func validateQuotaOwner(owner QuotaOwner) ([]byte, error) {
	blankExcept := func(allow ...string) bool {
		allowed := map[string]bool{}
		for _, field := range allow {
			allowed[field] = true
		}
		values := map[string]string{"task_id": owner.TaskID, "run_id": owner.RunID, "room_id": owner.RoomID, "attempt_id": owner.AttemptID, "turn": owner.Turn}
		for name, value := range values {
			if !allowed[name] && value != "" {
				return false
			}
		}
		return true
	}
	valid := false
	switch owner.Kind {
	case "ordinary":
		valid = blankExcept()
	case "task":
		valid = owner.TaskID != "" && blankExcept("task_id")
	case "pipeline":
		valid = owner.TaskID != "" && owner.RunID != "" && blankExcept("task_id", "run_id")
	case "room":
		valid = owner.RoomID != "" && owner.AttemptID != "" && blankExcept("room_id", "attempt_id", "turn") &&
			(owner.Turn == ThinkTankTurnOpening || owner.Turn == ThinkTankTurnDiscussion || owner.Turn == ThinkTankTurnClosing || owner.Turn == ThinkTankTurnJudge)
	}
	if !valid {
		return nil, ErrQuotaOwner
	}
	b, err := json.Marshal(owner)
	if err != nil || len(b) > MaxQuotaOwnerBytes {
		return nil, ErrQuotaOwner
	}
	return b, nil
}

func validateQuotaOwnerTx(tx *sql.Tx, owner QuotaOwner) error {
	var found int
	switch owner.Kind {
	case "ordinary":
		return nil
	case "task":
		if err := tx.QueryRow(`SELECT 1 FROM tasks WHERE task_id=?`, owner.TaskID).Scan(&found); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrQuotaOwner
			}
			return fmt.Errorf("state: validate quota task owner: %w", err)
		}
	case "pipeline":
		if err := tx.QueryRow(`SELECT 1 FROM pipeline_stage_tasks WHERE task_id=? AND run_id=?`, owner.TaskID, owner.RunID).Scan(&found); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrQuotaOwner
			}
			return fmt.Errorf("state: validate quota pipeline owner: %w", err)
		}
	case "room":
		if err := tx.QueryRow(`SELECT 1 FROM think_tank_attempts WHERE room_id=? AND attempt_id=? AND turn=?`, owner.RoomID, owner.AttemptID, owner.Turn).Scan(&found); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrQuotaOwner
			}
			return fmt.Errorf("state: validate quota room owner: %w", err)
		}
	default:
		return ErrQuotaOwner
	}
	return nil
}

// ObserveQuota inserts a new episode or atomically replaces the current one.
// Re-observing the same episode is idempotent and preserves all progress.
func (s *Store) ObserveQuota(in QuotaObservation) (QuotaIntent, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return QuotaIntent{}, fmt.Errorf("state: begin quota observation: %w", err)
	}
	defer tx.Rollback()
	q, err := observeQuotaTx(tx, in)
	if err != nil {
		return QuotaIntent{}, err
	}
	if err := tx.Commit(); err != nil {
		return QuotaIntent{}, err
	}
	return q, nil
}

// observeQuotaTx validates and writes one episode within the caller's existing
// transaction so an owner settlement and its recovery obligation commit together.
func observeQuotaTx(tx *sql.Tx, in QuotaObservation) (QuotaIntent, error) {
	if in.AgentID == "" || in.EpisodeID == "" || in.SourceGeneration == "" || in.ExecutingTurn == "" {
		return QuotaIntent{}, ErrQuotaConflict
	}
	owner, err := validateQuotaOwner(in.Owner)
	if err != nil {
		return QuotaIntent{}, err
	}
	if in.State != QuotaDisabled && in.State != QuotaUnknownReset && in.State != QuotaScheduled {
		return QuotaIntent{}, ErrQuotaConflict
	}
	if in.State == QuotaScheduled && (in.ResetAt == nil || in.DueAt == nil) {
		return QuotaIntent{}, ErrQuotaConflict
	}
	if in.State == QuotaScheduled && (!in.ResetAt.After(in.ObservedAt) || in.DueAt.Before(in.ResetAt.Add(QuotaResetBuffer))) {
		return QuotaIntent{}, ErrQuotaConflict
	}
	if in.State != QuotaScheduled && in.DueAt != nil {
		return QuotaIntent{}, ErrQuotaConflict
	}
	if in.ObservedAt.IsZero() || (in.Check && in.State != QuotaUnknownReset) ||
		(in.ResetSource != "" && in.ResetSource != "structured" && in.ResetSource != "text" && in.ResetSource != "snapshot") {
		return QuotaIntent{}, ErrQuotaConflict
	}
	if in.AntigravitySelection != "" {
		route := in.AntigravitySelection.Route()
		if route == "" || (in.Check && route != AntigravityQuotaIsolatedCheck) ||
			(in.State == QuotaScheduled && route != AntigravityQuotaKnownReset) {
			return QuotaIntent{}, ErrQuotaConflict
		}
	}
	if err := validateQuotaOwnerTx(tx, in.Owner); err != nil {
		return QuotaIntent{}, err
	}
	old, err := scanQuota(tx.QueryRow(quotaSelect+` WHERE agent_id = ?`, in.AgentID))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return QuotaIntent{}, fmt.Errorf("state: read current quota episode: %w", err)
	}
	exists := err == nil
	if exists && old.EpisodeID == in.EpisodeID {
		if old.AntigravitySelection != in.AntigravitySelection {
			return QuotaIntent{}, ErrQuotaConflict
		}
		// Later trustworthy evidence may fill an unknown reset (or replace a
		// pending check) for this exact interrupted turn. Cancellation/disable/
		// attempt receipts are never resurrected by a duplicate observation.
		if in.State == QuotaScheduled {
			if _, err := tx.Exec(`UPDATE quota_intents SET state='scheduled', next_action='continue', revision=revision+1, reset_at=?, due_at=?, reset_source=?, updated_at=?
WHERE agent_id=? AND episode_id=? AND revision=? AND (state='unknown_reset' OR state='scheduled' AND next_action='check') AND source_generation=? AND executing_turn=?`,
				formatOptionalTime(in.ResetAt), formatOptionalTime(in.DueAt), in.ResetSource, formatTime(timeNow()), in.AgentID, in.EpisodeID, old.Revision, in.SourceGeneration, in.ExecutingTurn); err != nil {
				return QuotaIntent{}, err
			}
		}
		return bindQuotaInputTx(tx, in)
	}
	revision := int64(1)
	if exists {
		if err := retireQuotaNoticeTx(tx, old); err != nil {
			return QuotaIntent{}, fmt.Errorf("state: retain replaced quota notice: %w", err)
		}
		revision = old.Revision + 1
	}
	// Renewed quota from this chain's own admitted continuation keeps its
	// identity and spent allowance; any other interruption starts a new chain.
	chainID, checks, checkReady := in.EpisodeID, 0, false
	if exists && old.State == QuotaClaimed && old.ProviderStarted && old.NextAction == QuotaActionContinue &&
		old.ContinuedGeneration == in.SourceGeneration && old.ContinuedTurn == in.ExecutingTurn {
		chainID, checks, checkReady = old.ChainID, old.ChecksStarted, old.CheckReady
	}
	state, action, reason, due := in.State, QuotaActionContinue, "", in.DueAt
	if in.Check {
		switch {
		case checkReady:
			// A successful small check was followed by quota on the real
			// continuation: hold rather than loop checks and wake-ups (FS-01.R51).
			state, reason = QuotaNeedsAttention, "check_ready_but_quota"
		case checks >= MaxQuotaChecks:
			state, reason = QuotaNeedsAttention, "check_exhausted"
		default:
			next := in.ObservedAt.Add(QuotaCheckInterval)
			state, action, due = QuotaScheduled, QuotaActionCheck, &next
		}
	}
	now := timeNow()
	_, err = tx.Exec(`INSERT INTO quota_intents(agent_id, episode_id, revision, source_generation, executing_turn, owner_json, observed_at, reset_at, due_at, state, reason_code, attempt_token, provider_started, continued_generation, continued_turn, notice_key, notice_confirmed, success_confirmed, manual_generation, manual_turn, updated_at, chain_id, next_action, checks_started, reset_source, antigravity_selection)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', 0, '', '', '', 0, 0, '', '', ?, ?, ?, ?, ?, ?)
ON CONFLICT(agent_id) DO UPDATE SET episode_id=excluded.episode_id, revision=excluded.revision,
source_generation=excluded.source_generation, executing_turn=excluded.executing_turn, owner_json=excluded.owner_json,
observed_at=excluded.observed_at, reset_at=excluded.reset_at, due_at=excluded.due_at, state=excluded.state,
reason_code=excluded.reason_code, attempt_token='', provider_started=0, continued_generation='', continued_turn='', notice_key='', notice_confirmed=0, success_confirmed=0, manual_generation='', manual_turn='', updated_at=excluded.updated_at,
chain_id=excluded.chain_id, next_action=excluded.next_action, checks_started=excluded.checks_started, reset_source=excluded.reset_source,
check_started=0, check_ready=0, antigravity_checked_selection='', antigravity_selection=excluded.antigravity_selection`,
		in.AgentID, in.EpisodeID, revision, in.SourceGeneration, in.ExecutingTurn, string(owner), formatTime(in.ObservedAt), formatOptionalTime(in.ResetAt), formatOptionalTime(due), state, reason, formatTime(now),
		chainID, action, checks, in.ResetSource, in.AntigravitySelection)
	if err != nil {
		return QuotaIntent{}, fmt.Errorf("state: write quota observation: %w", err)
	}
	return bindQuotaInputTx(tx, in)
}

// bindQuotaInputTx reads the written episode and binds the interrupted
// prompt's exact input receipts to its recovery chain. A renewed quota from the
// chain's own continuation keeps the chain, so earlier bindings still apply.
func bindQuotaInputTx(tx *sql.Tx, in QuotaObservation) (QuotaIntent, error) {
	q, err := scanQuota(tx.QueryRow(quotaSelect+` WHERE agent_id = ?`, in.AgentID))
	if err != nil {
		return QuotaIntent{}, err
	}
	for _, requestID := range in.SourceRequestIDs {
		if _, err := tx.Exec(`UPDATE attachment_receipts SET quota_chain_id=? WHERE agent_id=? AND request_id=? AND question_id IS NULL`, q.ChainID, in.AgentID, requestID); err != nil {
			return QuotaIntent{}, fmt.Errorf("state: bind quota input: %w", err)
		}
	}
	return q, nil
}

// settleQuotaInputTx marks the chain's still-uncertain input as consumed once
// its continuation succeeded from that history. Dismissed, claimed, released
// or failed input, and receipts of other chains, are untouched.
func settleQuotaInputTx(tx *sql.Tx, agentID, chainID string) ([]string, error) {
	if chainID == "" {
		return nil, nil
	}
	rows, err := tx.Query(`UPDATE attachment_receipts SET delivery='submitted', updated_at=?
WHERE agent_id=? AND quota_chain_id=? AND delivery='unknown' AND dismissed=0 AND recovery_attempt_id=''
RETURNING request_id`, formatTime(time.Now().UTC()), agentID, chainID)
	if err != nil {
		return nil, fmt.Errorf("state: settle quota input: %w", err)
	}
	defer rows.Close()
	var settled []string
	for rows.Next() {
		var requestID string
		if err := rows.Scan(&requestID); err != nil {
			return nil, err
		}
		settled = append(settled, requestID)
	}
	return settled, rows.Err()
}

func (s *Store) GetQuota(agentID string) (QuotaIntent, error) {
	q, err := scanQuota(s.db.QueryRow(quotaSelect+` WHERE agent_id = ?`, agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return QuotaIntent{}, ErrNotFound
	}
	return q, err
}

const quotaSelect = `SELECT agent_id, episode_id, revision, source_generation, executing_turn, owner_json, observed_at, reset_at, due_at, state, reason_code, attempt_token, provider_started, continued_generation, continued_turn, notice_key, notice_confirmed, success_confirmed, manual_generation, manual_turn, updated_at, chain_id, next_action, checks_started, reset_source, check_started, check_ready, check_backend, check_session, antigravity_selection, antigravity_checked_selection FROM quota_intents`

func scanQuota(row interface{ Scan(...any) error }) (QuotaIntent, error) {
	var q QuotaIntent
	var owner, observed, updated string
	var resetNull, dueNull sql.NullString
	err := row.Scan(&q.AgentID, &q.EpisodeID, &q.Revision, &q.SourceGeneration, &q.ExecutingTurn, &owner, &observed, &resetNull, &dueNull, &q.State, &q.ReasonCode, &q.AttemptToken, &q.ProviderStarted, &q.ContinuedGeneration, &q.ContinuedTurn, &q.NoticeKey, &q.NoticeConfirmed, &q.SuccessConfirmed, &q.ManualGeneration, &q.ManualTurn, &updated,
		&q.ChainID, &q.NextAction, &q.ChecksStarted, &q.ResetSource, &q.CheckStarted, &q.CheckReady, &q.CheckBackend, &q.CheckSession, &q.AntigravitySelection, &q.AntigravityCheckedSelection)
	if err != nil {
		return QuotaIntent{}, err
	}
	dec := json.NewDecoder(strings.NewReader(owner))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&q.Owner); err != nil {
		return QuotaIntent{}, fmt.Errorf("state: decode quota owner: %w", err)
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return QuotaIntent{}, fmt.Errorf("state: decode quota owner: trailing data")
	}
	if _, err := validateQuotaOwner(q.Owner); err != nil {
		return QuotaIntent{}, err
	}
	var errTime error
	if q.ObservedAt, errTime = parseTime(observed); errTime != nil {
		return QuotaIntent{}, wrapTimeErr("quota observed_at", errTime)
	}
	if q.UpdatedAt, errTime = parseTime(updated); errTime != nil {
		return QuotaIntent{}, wrapTimeErr("quota updated_at", errTime)
	}
	if q.ResetAt, errTime = parseOptionalTime(resetNull); errTime != nil {
		return QuotaIntent{}, wrapTimeErr("quota reset_at", errTime)
	}
	if q.DueAt, errTime = parseOptionalTime(dueNull); errTime != nil {
		return QuotaIntent{}, wrapTimeErr("quota due_at", errTime)
	}
	return q, nil
}

// DueQuotaIntents reads the first due page and fails on any unreadable row.
func (s *Store) DueQuotaIntents(now time.Time, limit int) ([]QuotaIntent, error) {
	page, err := s.DueQuotaIntentsAfter(now, DueQuotaCursor{}, limit)
	if err != nil {
		return nil, err
	}
	items := make([]QuotaIntent, 0, len(page))
	for _, row := range page {
		if row.Err != nil {
			return nil, row.Err
		}
		items = append(items, row.Intent)
	}
	return items, nil
}

// DueQuotaCursor is a position in the stored due order. It keeps the raw keys,
// so a row that cannot be decoded still has a place. Its zero value starts a
// sweep from the beginning.
type DueQuotaCursor struct{ due, agentID string }

// DueQuotaRow is one visited row of a due page. Err reports a row that could
// not be decoded; its cursor is still valid.
type DueQuotaRow struct {
	Intent QuotaIntent
	Cursor DueQuotaCursor
	Err    error
}

// DueQuotaIntentsAfter pages due intents in stored order. One unreadable row
// is reported in place and never hides the rows after it (TS-01.R49, INV §7).
func (s *Store) DueQuotaIntentsAfter(now time.Time, after DueQuotaCursor, limit int) ([]DueQuotaRow, error) {
	if limit < 1 || limit > MaxQuotaDueBatch {
		return nil, ErrQuotaConflict
	}
	rows, err := s.db.Query(quotaSelect+` WHERE state IN ('scheduled','deferred') AND due_at IS NOT NULL
AND due_at <= ? AND (due_at, agent_id) > (?, ?) ORDER BY due_at, agent_id LIMIT ?`,
		formatTime(now), after.due, after.agentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]DueQuotaRow, 0, limit)
	for rows.Next() {
		var row DueQuotaRow
		var agentID sql.NullString // SQLite lets a TEXT primary key hold NULL
		if err := scanColumns(rows, map[string]any{"due_at": &row.Cursor.due, "agent_id": &agentID}); err != nil {
			return nil, fmt.Errorf("state: read due quota order: %w", err)
		}
		row.Cursor.agentID = agentID.String
		if row.Intent, row.Err = scanQuota(rows); row.Err != nil {
			row.Err = fmt.Errorf("state: due quota intent %q: %w", row.Cursor.agentID, row.Err)
		}
		page = append(page, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return page, nil
}

// scanColumns reads only the named columns of the current row, leaving the row
// available for its full decode.
func scanColumns(rows *sql.Rows, want map[string]any) error {
	names, err := rows.Columns()
	if err != nil {
		return err
	}
	dest := make([]any, len(names))
	for i, name := range names {
		if d, ok := want[name]; ok {
			dest[i] = d
		} else {
			dest[i] = new(any)
		}
	}
	return rows.Scan(dest...)
}

// HoldDueQuotaWithoutOwner fences the observation by episode and revision.
func (s *Store) HoldDueQuotaWithoutOwner(q QuotaIntent) error {
	res, err := s.db.Exec(`UPDATE quota_intents SET state='needs_attention', revision=revision+1,
reason_code='owner_unavailable', due_at=NULL, updated_at=?
WHERE agent_id=? AND episode_id=? AND revision=? AND state IN ('scheduled','deferred')`,
		formatTime(timeNow()), q.AgentID, q.EpisodeID, q.Revision)
	return quotaCASResult(res, err)
}

func quotaCASResult(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrQuotaConflict
	}
	return nil
}

// ClaimQuota wins admission by episode, revision and unique attempt token.
func (s *Store) ClaimQuota(agentID, episode string, revision int64, token string) error {
	if token == "" || utf8.RuneCountInString(token) > 128 {
		return ErrQuotaConflict
	}
	now := formatTime(timeNow())
	res, err := s.db.Exec(`UPDATE quota_intents SET state='claimed', revision=revision+1, attempt_token=?, provider_started=0, continued_generation='', continued_turn='', notice_key='', notice_confirmed=0, success_confirmed=0, manual_generation='', manual_turn='', reason_code='', updated_at=? WHERE agent_id=? AND episode_id=? AND revision=? AND state IN ('scheduled','deferred') AND due_at IS NOT NULL AND due_at<=?`, token, now, agentID, episode, revision, now)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrQuotaConflict
	}
	return nil
}

func (s *Store) DeferQuota(agentID, episode string, revision int64, token string, due time.Time, reason string) error {
	if due.IsZero() || !validQuotaReason(reason) {
		return ErrQuotaConflict
	}
	res, err := s.db.Exec(`UPDATE quota_intents SET state='deferred', revision=revision+1, due_at=?, reason_code=?, provider_started=0, updated_at=? WHERE agent_id=? AND episode_id=? AND revision=? AND state='claimed' AND attempt_token=? AND provider_started=0 AND check_started=0`, formatTime(due), reason, formatTime(timeNow()), agentID, episode, revision, token)
	return quotaCASResult(res, err)
}

// PostponeQuotaToSnapshotReset returns an unstarted claim to the schedule at a
// strictly later snapshot reset plus the buffer (TS-04.R111). The next action,
// check allowance and reason code are unchanged; it only moves the wait.
func (s *Store) PostponeQuotaToSnapshotReset(agentID, episode string, revision int64, token string, reset time.Time) error {
	if reset.IsZero() {
		return ErrQuotaConflict
	}
	r := formatTime(reset.UTC())
	res, err := s.db.Exec(`UPDATE quota_intents SET state='scheduled', revision=revision+1, reset_at=?, due_at=?, reset_source='snapshot', updated_at=? WHERE agent_id=? AND episode_id=? AND revision=? AND state='claimed' AND attempt_token=? AND provider_started=0 AND check_started=0 AND (reset_at IS NULL OR reset_at<?)`,
		r, formatTime(reset.UTC().Add(QuotaResetBuffer)), formatTime(timeNow()), agentID, episode, revision, token, r)
	return quotaCASResult(res, err)
}

func (s *Store) MarkQuotaProviderStarted(agentID, episode string, revision int64, token, generation, turn string) error {
	return markQuotaProviderStartedTx(s.db, agentID, episode, revision, token, generation, turn)
}

func markQuotaProviderStartedTx(db execer, agentID, episode string, revision int64, token, generation, turn string) error {
	if generation == "" || turn == "" {
		return ErrQuotaConflict
	}
	res, err := db.Exec(`UPDATE quota_intents SET revision=revision+1, provider_started=1, continued_generation=?, continued_turn=?, updated_at=? WHERE agent_id=? AND episode_id=? AND revision=? AND state='claimed' AND attempt_token=? AND next_action='continue' AND check_started=0 AND provider_started=0`, generation, turn, formatTime(timeNow()), agentID, episode, revision, token)
	return quotaCASResult(res, err)
}

func (s *Store) MarkQuotaNotice(agentID, episode string, revision int64, token, key string) error {
	if key == "" || utf8.RuneCountInString(key) > 128 {
		return ErrQuotaConflict
	}
	res, err := s.db.Exec(`UPDATE quota_intents SET revision=revision+1, notice_key=?, updated_at=?
WHERE agent_id=? AND episode_id=? AND revision=? AND attempt_token=? AND provider_started=1 AND notice_key=''
AND (state='claimed' OR success_confirmed=1)`,
		key, formatTime(timeNow()), agentID, episode, revision, token)
	return quotaCASResult(res, err)
}

func (s *Store) BindQuotaManualTurn(agentID, generation, turn string) error {
	if agentID == "" || generation == "" || turn == "" {
		return ErrQuotaConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := bindQuotaManualTurnTx(tx, agentID, generation, turn); err != nil {
		return err
	}
	return tx.Commit()
}

func bindQuotaManualTurnTx(tx *sql.Tx, agentID, generation, turn string) error {
	q, err := scanQuota(tx.QueryRow(quotaSelect+` WHERE agent_id=?`, agentID))
	if errors.Is(err, sql.ErrNoRows) || err == nil && q.State == QuotaContinued {
		return nil
	}
	if err != nil {
		return err
	}
	if q.ManualGeneration == generation && q.ManualTurn == turn {
		return nil
	}
	if q.Owner.Kind == "task" {
		var assignedGeneration string
		err := tx.QueryRow(`SELECT assigned_generation FROM tasks WHERE task_id=? AND assigned_agent_id=? AND state IN (?,?) AND pending_release=0 AND pending_yield=0`+taskRunOpenClause,
			q.Owner.TaskID, agentID, TaskRunning, TaskWaiting).Scan(&assignedGeneration)
		if errors.Is(err, sql.ErrNoRows) || err == nil && assignedGeneration != q.SourceGeneration && assignedGeneration != q.ContinuedGeneration && assignedGeneration != q.ManualGeneration {
			return ErrQuotaOwner
		}
		if err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE tasks SET assigned_generation=?, execution_turn=?, revision=revision+1, updated_at=? WHERE task_id=? AND assigned_agent_id=? AND assigned_generation=? AND state IN (?,?) AND pending_release=0 AND pending_yield=0`+taskRunOpenClause,
			generation, turn, formatTime(timeNow()), q.Owner.TaskID, agentID, assignedGeneration, TaskRunning, TaskWaiting)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			if err != nil {
				return err
			}
			return ErrQuotaOwner
		}
	}
	res, err := tx.Exec(`UPDATE quota_intents SET revision=revision+1, manual_generation=?, manual_turn=?, updated_at=? WHERE agent_id=? AND episode_id=? AND revision=? AND state<>'continued'`, generation, turn, formatTime(timeNow()), agentID, q.EpisodeID, q.Revision)
	if err := quotaCASResult(res, err); err != nil {
		return err
	}
	return nil
}

func (s *Store) HoldQuotaManualTurn(agentID, generation, turn string, revision int64) error {
	if agentID == "" || generation == "" || turn == "" {
		return ErrQuotaConflict
	}
	res, err := s.db.Exec(`UPDATE quota_intents SET state='needs_attention', revision=revision+1,
reason_code='non_quota_failure', due_at=NULL, updated_at=?
WHERE agent_id=? AND manual_generation=? AND manual_turn=? AND revision=?
  AND state IN ('unknown_reset','scheduled','deferred','claimed','needs_attention')`,
		formatTime(timeNow()), agentID, generation, turn, revision)
	return quotaCASResult(res, err)
}

// ConfirmQuotaSuccess records the exact terminal result and its notice key in one write.
func (s *Store) ConfirmQuotaSuccess(agentID, episode string, revision int64, token, generation, turn, key string) error {
	if generation == "" || turn == "" || key == "" || utf8.RuneCountInString(key) > 128 {
		return ErrQuotaConflict
	}
	res, err := s.db.Exec(`UPDATE quota_intents SET revision=revision+1, success_confirmed=1, notice_key=?, updated_at=?
WHERE agent_id=? AND episode_id=? AND revision=? AND state='claimed' AND attempt_token=? AND provider_started=1
AND continued_generation=? AND continued_turn=? AND (notice_key='' OR notice_key=?)`,
		key, formatTime(timeNow()), agentID, episode, revision, token, generation, turn, key)
	return quotaCASResult(res, err)
}

// CompleteQuota records the confirmed continuation and, in the same
// transaction, settles the chain's interrupted input. It returns the request
// IDs whose recovery offer that settlement withdrew.
func (s *Store) CompleteQuota(agentID, episode string, revision int64, token, generation, turn string) ([]string, error) {
	if generation == "" || turn == "" {
		return nil, ErrQuotaConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q, err := scanQuota(tx.QueryRow(quotaSelect+` WHERE agent_id=?`, agentID))
	if err != nil {
		return nil, err
	}
	res, err := tx.Exec(`UPDATE quota_intents SET state='continued', revision=revision+1, due_at=NULL, reason_code='', updated_at=?
WHERE agent_id=? AND episode_id=? AND revision=? AND attempt_token=? AND provider_started=1
AND continued_generation=? AND continued_turn=? AND notice_key<>'' AND notice_confirmed=1 AND success_confirmed=1
AND (state='claimed' OR (state='needs_attention' AND reason_code='uncertain_delivery'))`,
		formatTime(timeNow()), agentID, episode, revision, token, generation, turn)
	if err := quotaCASResult(res, err); err != nil {
		return nil, err
	}
	if q.Owner.Kind == "room" {
		if err := releaseQuotaRoomHoldTx(tx, q.Owner.RoomID); err != nil {
			return nil, err
		}
	}
	settled, err := settleQuotaInputTx(tx, agentID, q.ChainID)
	if err != nil {
		return nil, err
	}
	return settled, tx.Commit()
}

func (s *Store) HoldQuota(agentID, episode string, revision int64, token, reason string) error {
	if !validQuotaReason(reason) {
		return ErrQuotaConflict
	}
	res, err := s.db.Exec(`UPDATE quota_intents SET state='needs_attention', revision=revision+1, reason_code=?, due_at=NULL, updated_at=? WHERE agent_id=? AND episode_id=? AND revision=? AND state='claimed' AND attempt_token=?`, reason, formatTime(timeNow()), agentID, episode, revision, token)
	return quotaCASResult(res, err)
}

func (s *Store) CancelQuota(agentID, episode string, revision int64, token string) error {
	res, err := s.db.Exec(`UPDATE quota_intents SET state='cancelled', revision=revision+1, due_at=NULL, updated_at=? WHERE agent_id=? AND episode_id=? AND revision=? AND state IN ('scheduled','deferred','claimed') AND attempt_token=?`, formatTime(timeNow()), agentID, episode, revision, token)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrQuotaConflict
	}
	return nil
}

// CancelPendingQuotas invalidates all unstarted intents when policy is disabled.
// Already-cancelled identities are included so saving false again can repair a
// failed projection publication without changing their revisions.
func (s *Store) CancelPendingQuotas() ([]string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE quota_intents SET state='cancelled', revision=revision+1, due_at=NULL, updated_at=? WHERE state IN ('scheduled','deferred','claimed') AND provider_started=0`, formatTime(timeNow())); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT agent_id FROM quota_intents WHERE state='cancelled' AND provider_started=0 ORDER BY agent_id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		q, err := scanQuota(tx.QueryRow(quotaSelect+` WHERE agent_id=?`, id))
		if err != nil {
			return nil, err
		}
		if q.Owner.Kind == "room" {
			if err := releaseQuotaRoomHoldTx(tx, q.Owner.RoomID); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}

// RecoverQuotaClaims repairs process-owned claims after a restart. A claim with
// no recorded provider effect is readmittable; uncertain delivery needs review.
func (s *Store) RecoverQuotaClaims() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := formatTime(timeNow())
	// A started check spent its allowance and cannot authorize anything after
	// restart; its recorded session stays for exact cleanup (TS-10.R47).
	if _, err := tx.Exec(`UPDATE quota_intents SET state='needs_attention', revision=revision+1, due_at=NULL, attempt_token='', check_started=0, reason_code='check_interrupted', updated_at=? WHERE state='claimed' AND check_started=1`, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE quota_intents SET state='scheduled', revision=revision+1, attempt_token='', reason_code='', updated_at=? WHERE state='claimed' AND provider_started=0`, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE quota_intents SET state='needs_attention', revision=revision+1, due_at=NULL, reason_code='uncertain_delivery', updated_at=? WHERE state='claimed' AND provider_started=1 AND success_confirmed=0 AND (notice_key='' OR notice_confirmed=1)`, now); err != nil {
		return err
	}
	return tx.Commit()
}

func validQuotaReason(reason string) bool {
	switch reason {
	case "busy", "capacity", "store_failure", "owner_unavailable", "project_ineligible", "archived", "provider_start_failed", "uncertain_delivery", "non_quota_failure", "invalid_owner", "selection_unavailable",
		"check_unsupported", "check_failed", "check_timeout", "check_exhausted", "check_interrupted", "check_cleanup_failed", "check_ready_but_quota":
		return true
	}
	return false
}
