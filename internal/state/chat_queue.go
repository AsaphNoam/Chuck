package state

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ChatQueueCapacity bounds the follow-ups waiting apart from the current turn
// (FS-03.R132).
const ChatQueueCapacity = 5

// ChatHandoffLease is how long a draft handoff withdrawal stays owned by the
// browser that requested it (FS-03.R133, TS-02.R73).
const ChatHandoffLease = 2 * time.Minute

var (
	// ErrChatQueueFull refuses a Send that would exceed ChatQueueCapacity.
	ErrChatQueueFull = errors.New("state: chat queue is full")
	// ErrChatQueueChanged means the addressed entry is no longer pending at
	// the expected revision, or is not the head a claim required.
	ErrChatQueueChanged = errors.New("state: chat queue entry changed")
	// ErrChatQueueRequestConflict means an edit request ID was reused with a
	// different payload.
	ErrChatQueueRequestConflict = errors.New("state: chat queue request id conflict")
	// ErrChatHandoffExpired refuses an acknowledgement that no longer owns the
	// withdrawal.
	ErrChatHandoffExpired = errors.New("state: chat handoff expired")
	// ErrDraftSendRefused means a draft-tracked request ID was durably refused
	// before admission and can never be admitted (TS-02.R73).
	ErrDraftSendRefused = errors.New("state: draft-tracked send was refused")
)

// Steer claims keep their queue slot until settlement (TS-01.R54).
const steerClaimTurn = "steer"

// chatQueueCounted selects entries that occupy queue capacity.
const chatQueueCounted = `queue_entry_id<>'' AND (delivery='held' OR (delivery='claimed' AND claim_turn_id='` + steerClaimTurn + `'))`

// ChatEnqueue carries the queue placement of an accepted Send.
type ChatEnqueue struct {
	Generation string
	AfterSeq   int64
	Manual     bool
}

func newHeldID() string { return "hold_" + rand.Text() }

// QueueChatInput turns the accepted prepared receipt of requestID into the
// newest pending chat follow-up of the live generation. The bound check and
// the pending transition are one transaction (TS-02.R73).
func (s *Store) QueueChatInput(agentID, requestID string, e ChatEnqueue) (AttachmentReceipt, error) {
	if e.Generation == "" {
		return AttachmentReceipt{}, fmt.Errorf("state: chat queue entry needs a generation")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return AttachmentReceipt{}, err
	}
	defer tx.Rollback()
	var count int
	var maxOrder int64
	if err := tx.QueryRow(`SELECT COUNT(*) FROM attachment_receipts WHERE agent_id=? AND `+chatQueueCounted, agentID).Scan(&count); err != nil {
		return AttachmentReceipt{}, err
	}
	if count >= ChatQueueCapacity {
		return AttachmentReceipt{}, ErrChatQueueFull
	}
	if err := tx.QueryRow(`SELECT COALESCE(MAX(queue_order),0) FROM attachment_receipts WHERE agent_id=?`, agentID).Scan(&maxOrder); err != nil {
		return AttachmentReceipt{}, err
	}
	if err := admitPreparedDraftTx(tx, agentID, requestID); err != nil {
		return AttachmentReceipt{}, err
	}
	res, err := tx.Exec(`UPDATE attachment_receipts SET delivery='held',draft_provisional=0,queue_generation=?,queue_entry_id=?,queue_order=?,revision=1,after_seq=?,updated_at=?
WHERE agent_id=? AND request_id=? AND delivery='prepared' AND assignment_task_id='' AND queue_entry_id=''`,
		e.Generation, newHeldID(), maxOrder+1, e.AfterSeq, formatTime(time.Now().UTC()), agentID, requestID)
	if err != nil {
		return AttachmentReceipt{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AttachmentReceipt{}, ErrChatQueueChanged
	}
	if e.Manual {
		if _, err := requestChatManualAdmissionTx(tx, agentID, ChatManualAdmission{RequestID: requestID, Generation: e.Generation}); err != nil {
			return AttachmentReceipt{}, err
		}
	}
	r, err := scanAttachmentReceipt(tx.QueryRow(`SELECT `+attachmentReceiptColumns+` FROM attachment_receipts WHERE agent_id=? AND request_id=?`, agentID, requestID))
	if err != nil {
		return AttachmentReceipt{}, err
	}
	return r, tx.Commit()
}

// ClaimDirectChatInput claims a prepared receipt for the turn a direct Send
// reserved (TS-01.R54 step 1).
func (s *Store) ClaimDirectChatInput(agentID, requestID, turnID string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err := admitPreparedDraftTx(tx, agentID, requestID); err != nil {
		return false, err
	}
	res, err := tx.Exec(`UPDATE attachment_receipts SET delivery='claimed',draft_provisional=0,claim_turn_id=?,index_pending=1,updated_at=? WHERE agent_id=? AND request_id=? AND delivery='prepared' AND assignment_task_id=''`,
		turnID, formatTime(time.Now().UTC()), agentID, requestID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	return true, tx.Commit()
}

func admitPreparedDraftTx(tx *sql.Tx, agentID, requestID string) error {
	var tracked bool
	err := tx.QueryRow(`SELECT draft_provisional FROM attachment_receipts WHERE agent_id=? AND request_id=?`, agentID, requestID).Scan(&tracked)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return decideDraftAdmission(tx, agentID, requestID, tracked)
}

const activeChatQueue = `queue_entry_id<>'' AND delivery IN ('held','claimed')`

const chatQueuePage = `SELECT ` + attachmentReceiptColumns + ` FROM attachment_receipts
WHERE agent_id=? AND ` + activeChatQueue + ` ORDER BY queue_order LIMIT ?`

// ChatQueue lists the conversation's waiting entries oldest first, including a
// claimed head still being admitted (FS-03.R133). It is bounded by capacity
// plus the claimed head.
func (s *Store) ChatQueue(agentID string) ([]AttachmentReceipt, error) {
	rows, err := s.db.Query(chatQueuePage, agentID, ChatQueueCapacity+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AttachmentReceipt{}
	for rows.Next() {
		r, err := scanAttachmentReceipt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ChatQueueEntry reads one entry by its held ID in any state.
func (s *Store) ChatQueueEntry(agentID, heldID string) (AttachmentReceipt, error) {
	return scanAttachmentReceipt(s.db.QueryRow(`SELECT `+attachmentReceiptColumns+` FROM attachment_receipts WHERE agent_id=? AND queue_entry_id=?`, agentID, heldID))
}

// ChatQueueHead returns the oldest pending (unclaimed) entry.
func (s *Store) ChatQueueHead(agentID string) (AttachmentReceipt, error) {
	return chatQueueHead(s.db, agentID)
}

func chatQueueHead(db queryRower, agentID string) (AttachmentReceipt, error) {
	return scanAttachmentReceipt(db.QueryRow(`SELECT `+attachmentReceiptColumns+` FROM attachment_receipts
WHERE agent_id=? AND `+activeChatQueue+` AND delivery='held' ORDER BY queue_order LIMIT 1`, agentID))
}

// ReviseChatQueueEntry saves an edit to a pending entry in place (FS-03.R135,
// TS-03.R99). An exact retry of the entry's latest edit replays it in any
// state; reuse of that edit ID with other content conflicts. Otherwise the
// entry must still be pending at expectedRevision.
func (s *Store) ReviseChatQueueEntry(agentID, heldID string, expectedRevision int64, editRequestID, editHash, messageJSON string) (AttachmentReceipt, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return AttachmentReceipt{}, false, err
	}
	defer tx.Rollback()
	var editID, hash string
	err = tx.QueryRow(`SELECT edit_request_id,edit_payload_hash FROM attachment_receipts WHERE agent_id=? AND queue_entry_id=?`, agentID, heldID).Scan(&editID, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return AttachmentReceipt{}, false, ErrChatQueueChanged
	}
	if err != nil {
		return AttachmentReceipt{}, false, err
	}
	if editID != "" && editID == editRequestID {
		if hash != editHash {
			return AttachmentReceipt{}, false, ErrChatQueueRequestConflict
		}
		r, err := scanAttachmentReceipt(tx.QueryRow(`SELECT `+attachmentReceiptColumns+` FROM attachment_receipts WHERE agent_id=? AND queue_entry_id=?`, agentID, heldID))
		return r, true, err
	}
	res, err := tx.Exec(`UPDATE attachment_receipts SET message_json=?,revision=revision+1,edit_request_id=?,edit_payload_hash=?,updated_at=?
WHERE agent_id=? AND queue_entry_id=? AND delivery='held' AND revision=? AND input_kind<>'side_chat_status'`, messageJSON, editRequestID, editHash, formatTime(time.Now().UTC()), agentID, heldID, expectedRevision)
	if err != nil {
		return AttachmentReceipt{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AttachmentReceipt{}, false, ErrChatQueueChanged
	}
	r, err := scanAttachmentReceipt(tx.QueryRow(`SELECT `+attachmentReceiptColumns+` FROM attachment_receipts WHERE agent_id=? AND queue_entry_id=?`, agentID, heldID))
	if err != nil {
		return AttachmentReceipt{}, false, err
	}
	return r, false, tx.Commit()
}

// ChatQueueClaim addresses the head a claim takes. An empty HeldID takes the
// current head; otherwise the head must be that entry at Revision.
type ChatQueueClaim struct {
	Generation, TurnID, HeldID string
	Revision                   int64
	Steer                      bool
	Manual                     *ChatManualAdmission
	QuotaBlocked               bool
	PendingManualOnly          bool
	RequireSinglePending       bool
}

// ClaimChatQueueHead fences the oldest pending entry to one generation, turn
// and revision (TS-01.R54 step 1). The claim sets index_pending and clears any
// pending manual admission. It reports false when no entry is pending.
func (s *Store) ClaimChatQueueHead(agentID string, c ChatQueueClaim) (AttachmentReceipt, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return AttachmentReceipt{}, false, err
	}
	defer tx.Rollback()
	head, err := chatQueueHead(tx, agentID)
	if errors.Is(err, ErrNotFound) {
		if c.HeldID != "" {
			return AttachmentReceipt{}, false, ErrChatQueueChanged
		}
		return AttachmentReceipt{}, false, nil
	}
	if err != nil {
		return AttachmentReceipt{}, false, err
	}
	if head.QueueGeneration != c.Generation || c.HeldID != "" && (head.QueueEntryID != c.HeldID || head.Revision != c.Revision) {
		return AttachmentReceipt{}, false, ErrChatQueueChanged
	}
	if c.Steer && head.InputKind == SideChatStatusKind {
		return AttachmentReceipt{}, false, ErrChatQueueChanged
	}
	if c.RequireSinglePending {
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM attachment_receipts WHERE agent_id=? AND queue_entry_id<>'' AND delivery='held'`, agentID).Scan(&count); err != nil {
			return AttachmentReceipt{}, false, err
		}
		if count != 1 {
			return AttachmentReceipt{}, false, ErrChatQueueChanged
		}
	}
	if c.Manual != nil {
		head, err = requestChatManualAdmissionTx(tx, agentID, *c.Manual)
		if err != nil {
			return AttachmentReceipt{}, false, err
		}
	}
	if !c.Steer {
		if head.ManualAdmissionRequestID != "" {
			active, err := cancelChatQuotaTx(tx, agentID)
			if err != nil {
				return head, false, err
			}
			if active {
				if c.Manual != nil {
					err = tx.Commit()
				}
				return head, false, err
			}
			if err := bindQuotaManualTurnTx(tx, agentID, c.Generation, c.TurnID); err != nil {
				return AttachmentReceipt{}, false, err
			}
		} else if c.QuotaBlocked || c.PendingManualOnly {
			return AttachmentReceipt{}, false, nil
		}
	}
	turn := c.TurnID
	if c.Steer {
		turn = steerClaimTurn
	}
	res, err := tx.Exec(`UPDATE attachment_receipts SET delivery='claimed',claim_turn_id=?,index_pending=1,manual_admission_request_id='',updated_at=?
WHERE agent_id=? AND request_id=? AND delivery='held' AND revision=?`, turn, formatTime(time.Now().UTC()), agentID, head.RequestID, head.Revision)
	if err != nil {
		return AttachmentReceipt{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AttachmentReceipt{}, false, ErrChatQueueChanged
	}
	head.Delivery, head.ClaimTurnID, head.IndexPending, head.ManualAdmissionRequestID = "claimed", turn, true, ""
	return head, true, tx.Commit()
}

// RestoreSteerHead returns a definitely refused Steer promotion to its place
// at the head, with the same entry identity and revision (TS-01.R54). The
// receipt may already record the uncertainty reserved before the native call.
func (s *Store) RestoreSteerHead(agentID, requestID string) (bool, error) {
	return s.chatTransition(`UPDATE attachment_receipts SET delivery='held',claim_turn_id='',index_pending=0,updated_at=?
WHERE agent_id=? AND request_id=? AND queue_entry_id<>'' AND claim_turn_id='`+steerClaimTurn+`' AND delivery IN ('claimed','unknown')`,
		formatTime(time.Now().UTC()), agentID, requestID)
}

// ClaimSteerFallback transfers a no-consumption Steer to its ordinary prompt
// turn. With no turn yet, retain it under the Steer claim until handoff.
func (s *Store) ClaimSteerFallback(agentID, requestID, turnID string) (bool, error) {
	if turnID == "" {
		turnID = steerClaimTurn
	}
	return s.chatTransition(`UPDATE attachment_receipts
SET delivery='claimed',claim_turn_id=?,index_pending=1,updated_at=?
WHERE agent_id=? AND request_id=? AND dismissed=0 AND recovery_attempt_id=''
AND ((action='steer' AND claim_turn_id='' AND delivery='unknown')
  OR (claim_turn_id='`+steerClaimTurn+`' AND delivery IN ('claimed','unknown')))`,
		turnID, formatTime(time.Now().UTC()), agentID, requestID)
}

// MarkChatInputWriting is the pre-write hook's commit (TS-01.R54 step 4). It
// succeeds only for the exact claim.
func (s *Store) MarkChatInputWriting(agentID, requestID, claimTurn string) (bool, error) {
	return s.chatTransition(`UPDATE attachment_receipts SET delivery='writing',updated_at=? WHERE agent_id=? AND request_id=? AND delivery='claimed' AND claim_turn_id=?`,
		formatTime(time.Now().UTC()), agentID, requestID, claimTurn)
}

// ReleaseChatInputUnsent releases an exact claim before any byte was written.
func (s *Store) ReleaseChatInputUnsent(agentID, requestID, claimTurn string) (bool, error) {
	return s.chatTransition(`UPDATE attachment_receipts SET delivery=CASE WHEN question_id IS NULL THEN 'released' ELSE 'failed' END,
release_reason='unsent',updated_at=? WHERE agent_id=? AND request_id=? AND delivery='claimed' AND claim_turn_id=?`,
		formatTime(time.Now().UTC()), agentID, requestID, claimTurn)
}

// SettleChatInputWritten settles an exact writing receipt as submitted or
// unknown under the shared classifier (TS-01.R54 step 5).
func (s *Store) SettleChatInputWritten(agentID, requestID, claimTurn, delivery string) (bool, error) {
	if delivery != "submitted" && delivery != "unknown" {
		return false, fmt.Errorf("state: invalid written settlement %q", delivery)
	}
	return s.chatTransition(`UPDATE attachment_receipts SET delivery=?,updated_at=? WHERE agent_id=? AND request_id=? AND delivery='writing' AND claim_turn_id=?`,
		delivery, formatTime(time.Now().UTC()), agentID, requestID, claimTurn)
}

// IndexPendingChatInputs lists receipts whose transcript and index still need
// reconciliation, in rowid order after the previous page's position. It reads
// only the receipt fields needed by repair, independently of the queue payload.
func (s *Store) IndexPendingChatInputs(after int64, limit int) ([]AttachmentReceipt, int64, error) {
	rows, err := s.db.Query(`SELECT rowid,agent_id,request_id,delivery,release_reason FROM attachment_receipts
WHERE index_pending=1 AND delivery NOT IN ('claimed','writing') AND rowid>? ORDER BY rowid LIMIT ?`, after, limit)
	if err != nil {
		return nil, after, err
	}
	defer rows.Close()
	out := []AttachmentReceipt{}
	position := after
	for rows.Next() {
		var r AttachmentReceipt
		if err := rows.Scan(&position, &r.AgentID, &r.RequestID, &r.Delivery, &r.ReleaseReason); err != nil {
			return nil, after, err
		}
		out = append(out, r)
	}
	return out, position, rows.Err()
}

// ClearChatIndexPending records that a written prompt reached the index, or
// that a released prompt has nothing to index (TS-02.R73).
func (s *Store) ClearChatIndexPending(agentID, requestID string) error {
	_, err := s.db.Exec(`UPDATE attachment_receipts SET index_pending=0,updated_at=? WHERE agent_id=? AND request_id=? AND index_pending=1`, formatTime(time.Now().UTC()), agentID, requestID)
	return err
}

// ChatPromptVisible resolves a pending_write user event against its receipt:
// visible only once the receipt reached writing, submitted or unknown
// (TS-01.R54). known is false when no receipt exists for the request.
func (s *Store) ChatPromptVisible(agentID, requestID string) (visible, known bool, err error) {
	return s.chatPromptVisible(context.Background(), agentID, requestID)
}

func (s *Store) chatPromptVisible(ctx context.Context, agentID, requestID string) (visible, known bool, err error) {
	var delivery string
	err = s.receipts.QueryRowContext(ctx, `SELECT delivery FROM attachment_receipts WHERE agent_id=? AND request_id=?`, agentID, requestID).Scan(&delivery)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return delivery == "writing" || delivery == "submitted" || delivery == "unknown", true, nil
}

// ChatPromptVisibility is the transcript readers' receipt authority for
// pending_write prompts (TS-01.R54). An exact receipt decides; with no
// receipt the reader falls back to the synced marker. A receipt that cannot
// be read hides the prompt: an unavailable store is never visibility proof.
func (s *Store) ChatPromptVisibility(ctx context.Context, agentID, requestID string) (visible, decided bool) {
	visible, known, err := s.chatPromptVisible(ctx, agentID, requestID)
	if err != nil {
		return false, true
	}
	return visible, known
}

func (s *Store) chatTransition(query string, args ...any) (bool, error) {
	res, err := s.db.Exec(query, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ReleaseChatQueue releases every pending entry of the generation for
// individual recovery on Stop, exit or replacement (FS-03.R134). An empty
// generation releases them all.
func (s *Store) ReleaseChatQueue(agentID, generation string) ([]string, error) {
	rows, err := s.db.Query(`UPDATE attachment_receipts SET delivery='released',manual_admission_request_id='',updated_at=?
WHERE agent_id=? AND queue_entry_id<>'' AND delivery='held' AND (?='' OR queue_generation=?) RETURNING request_id`, formatTime(time.Now().UTC()), agentID, generation, generation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ChatWithdrawal addresses one pending entry. Revision 0 skips the revision
// check for legacy callers. Handoff requests a draft handoff lease.
type ChatWithdrawal struct {
	HeldID   string
	Revision int64
	Handoff  bool
}

// WithdrawChatQueueEntry removes one pending entry from delivery. A handoff
// withdrawal of plain text moves it to withdrawing with a fresh token and
// lease; every other withdrawal releases it for recovery (TS-02.R73).
func (s *Store) WithdrawChatQueueEntry(agentID string, w ChatWithdrawal, plainText bool) (AttachmentReceipt, string, time.Time, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return AttachmentReceipt{}, "", time.Time{}, err
	}
	defer tx.Rollback()
	r, err := scanAttachmentReceipt(tx.QueryRow(`SELECT `+attachmentReceiptColumns+` FROM attachment_receipts WHERE agent_id=? AND queue_entry_id=?`, agentID, w.HeldID))
	if errors.Is(err, ErrNotFound) {
		return AttachmentReceipt{}, "", time.Time{}, ErrChatQueueChanged
	}
	if err != nil {
		return AttachmentReceipt{}, "", time.Time{}, err
	}
	if r.Delivery != "held" || w.Revision != 0 && r.Revision != w.Revision {
		return AttachmentReceipt{}, "", time.Time{}, ErrChatQueueChanged
	}
	now := time.Now().UTC()
	token, expires := "", time.Time{}
	delivery := "released"
	if w.Handoff && r.InputKind == SideChatStatusKind {
		return AttachmentReceipt{}, "", time.Time{}, ErrChatQueueChanged
	}
	if w.Handoff && plainText {
		delivery, token, expires = "withdrawing", "hand_"+rand.Text(), now.Add(ChatHandoffLease)
	}
	expiresText := ""
	if token != "" {
		expiresText = formatTime(expires)
	}
	res, err := tx.Exec(`UPDATE attachment_receipts SET delivery=?,handoff_token=?,handoff_expires_at=?,manual_admission_request_id='',updated_at=?
WHERE agent_id=? AND request_id=? AND delivery='held' AND revision=?`, delivery, token, expiresText, formatTime(now), agentID, r.RequestID, r.Revision)
	if err != nil {
		return AttachmentReceipt{}, "", time.Time{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AttachmentReceipt{}, "", time.Time{}, ErrChatQueueChanged
	}
	r.Delivery = delivery
	return r, token, expires, tx.Commit()
}

// AcknowledgeChatHandoff settles a withdrawing receipt as dismissed once its
// issuing browser durably stored the text. A retry with the settling token
// replays success without a state change. The result reports whether this
// call settled the handoff; any other token or an expired lease is refused.
func (s *Store) AcknowledgeChatHandoff(agentID, requestID, token string, now time.Time) (bool, error) {
	if token == "" {
		return false, ErrChatHandoffExpired
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var delivery, current, settled, expires string
	err = tx.QueryRow(`SELECT delivery,handoff_token,handoff_settled_token,handoff_expires_at FROM attachment_receipts WHERE agent_id=? AND request_id=?`, agentID, requestID).Scan(&delivery, &current, &settled, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrChatHandoffExpired
	}
	if err != nil {
		return false, err
	}
	if settled == token {
		return false, nil
	}
	if delivery != "withdrawing" || current != token || expires <= formatTime(now) {
		return false, ErrChatHandoffExpired
	}
	if _, err := tx.Exec(`UPDATE attachment_receipts SET delivery='released',dismissed=1,handoff_token='',handoff_expires_at='',handoff_settled_token=?,updated_at=? WHERE agent_id=? AND request_id=?`,
		token, formatTime(now), agentID, requestID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// ReleaseChatHandoff returns a withdrawing receipt to recovery at once.
func (s *Store) ReleaseChatHandoff(agentID, requestID, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	return s.chatTransition(`UPDATE attachment_receipts SET delivery='released',handoff_token='',handoff_expires_at='',updated_at=? WHERE agent_id=? AND request_id=? AND delivery='withdrawing' AND handoff_token=?`,
		formatTime(time.Now().UTC()), agentID, requestID, token)
}

// ExpireChatHandoffs records released state for a batch of lapsed leases and
// returns the affected receipts so their recovery change can be published.
func (s *Store) ExpireChatHandoffs(now time.Time, limit int) ([]AttachmentReceipt, error) {
	stamp := formatTime(now)
	rows, err := s.db.Query(`UPDATE attachment_receipts SET delivery='released',handoff_token='',handoff_expires_at='',updated_at=?
WHERE rowid IN (SELECT rowid FROM attachment_receipts WHERE delivery='withdrawing' AND handoff_expires_at<=?
ORDER BY handoff_expires_at LIMIT ?) RETURNING agent_id,request_id`, stamp, stamp, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AttachmentReceipt{}
	for rows.Next() {
		var r AttachmentReceipt
		if err := rows.Scan(&r.AgentID, &r.RequestID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// NextChatHandoffExpiry reports the earliest open lease, for the server timer.
func (s *Store) NextChatHandoffExpiry() (time.Time, bool, error) {
	var v sql.NullString
	if err := s.db.QueryRow(`SELECT MIN(handoff_expires_at) FROM attachment_receipts WHERE delivery='withdrawing'`).Scan(&v); err != nil {
		return time.Time{}, false, err
	}
	if !v.Valid || v.String == "" {
		return time.Time{}, false, nil
	}
	t, err := parseTime(v.String)
	return t, err == nil, err
}

// ChatManualAdmission records a request to admit the head manually while the
// generation is quota-blocked (TS-01.R54, TS-02.R73).
type ChatManualAdmission struct {
	RequestID  string
	Generation string
	// HeldID and Revision address the displayed head for Send now. Empty for
	// a Send, which coalesces onto the current head.
	HeldID   string
	Revision int64
	SendNow  bool
}

// RequestChatManualAdmission sets the head's pending manual admission if none
// is recorded, and writes a Send now admission row in the same transaction.
// The head receipt is returned.
func (s *Store) RequestChatManualAdmission(agentID string, m ChatManualAdmission) (AttachmentReceipt, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return AttachmentReceipt{}, err
	}
	defer tx.Rollback()
	head, err := requestChatManualAdmissionTx(tx, agentID, m)
	if err != nil {
		return AttachmentReceipt{}, err
	}
	return head, tx.Commit()
}

func requestChatManualAdmissionTx(tx *sql.Tx, agentID string, m ChatManualAdmission) (AttachmentReceipt, error) {
	if m.SendNow {
		if err := checkSendNowID(tx, agentID, m.RequestID); err != nil {
			return AttachmentReceipt{}, err
		}
		if err := checkChatMessageID(tx, agentID, m.RequestID); err != nil {
			return AttachmentReceipt{}, err
		}
	}
	head, err := chatQueueHead(tx, agentID)
	if errors.Is(err, ErrNotFound) {
		return AttachmentReceipt{}, ErrChatQueueChanged
	}
	if err != nil {
		return AttachmentReceipt{}, err
	}
	if m.Generation != "" && head.QueueGeneration != m.Generation || m.SendNow && (head.QueueEntryID != m.HeldID || head.Revision != m.Revision) {
		return AttachmentReceipt{}, ErrChatQueueChanged
	}
	if head.ManualAdmissionRequestID == "" {
		if _, err := tx.Exec(`UPDATE attachment_receipts SET manual_admission_request_id=? WHERE agent_id=? AND request_id=? AND delivery='held'`, m.RequestID, agentID, head.RequestID); err != nil {
			return AttachmentReceipt{}, err
		}
		head.ManualAdmissionRequestID = m.RequestID
	}
	if m.SendNow {
		if _, err := tx.Exec(`INSERT INTO chat_queue_admissions(agent_id,request_id,head_request_id,held_id,revision,created_at) VALUES(?,?,?,?,?,?)`,
			agentID, m.RequestID, head.RequestID, head.QueueEntryID, head.Revision, formatTime(time.Now().UTC())); err != nil {
			return AttachmentReceipt{}, err
		}
	}
	if m.Generation != "" {
		if _, err := cancelChatQuotaTx(tx, agentID); err != nil {
			return AttachmentReceipt{}, err
		}
	}
	return head, nil
}

// cancelChatQuotaTx arbitrates manual admission against the current episode,
// including a replacement created while the head waited on a continuation.
func cancelChatQuotaTx(tx *sql.Tx, agentID string) (active bool, err error) {
	q, err := scanQuota(tx.QueryRow(quotaSelect+` WHERE agent_id=?`, agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if q.State == QuotaClaimed && q.ProviderStarted {
		return true, nil
	}
	// Settled attempts can retain provider_started; it only gates a live claim.
	cancelled, err := cancelQuotaEpisodeTx(tx, quotaControlSnapshot(q), true)
	if err == nil && cancelled && q.Owner.Kind == "room" {
		err = releaseQuotaRoomHoldTx(tx, q.Owner.RoomID)
	}
	return false, err
}

// ChatQueueAdmission resolves a Send now request ID to the head receipt it
// admitted, so replay projects that receipt's current state.
func (s *Store) ChatQueueAdmission(agentID, requestID string) (AttachmentReceipt, string, int64, error) {
	var head, heldID string
	var revision int64
	err := s.db.QueryRow(`SELECT head_request_id,held_id,revision FROM chat_queue_admissions WHERE agent_id=? AND request_id=?`, agentID, requestID).Scan(&head, &heldID, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return AttachmentReceipt{}, "", 0, ErrNotFound
	}
	if err != nil {
		return AttachmentReceipt{}, "", 0, err
	}
	r, err := s.AttachmentReceipt(agentID, head)
	if errors.Is(err, ErrNotFound) {
		return AttachmentReceipt{}, "", 0, errors.New("state: Send now admission is missing its head receipt")
	}
	return r, heldID, revision, err
}

// admitDraftDecision records the exact accepted decision for a draft-tracked
// Send in the admitting transaction. A recorded refusal wins (TS-02.R73).
func checkDraftRefusal(tx *sql.Tx, agentID, requestID string) error {
	var decision string
	err := tx.QueryRow(`SELECT decision FROM draft_send_decisions WHERE agent_id=? AND request_id=?`, agentID, requestID).Scan(&decision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && decision == "refused" {
		return ErrDraftSendRefused
	}
	return err
}

func decideDraftAdmission(tx *sql.Tx, agentID, requestID string, tracked bool) error {
	if err := checkDraftRefusal(tx, agentID, requestID); err != nil || !tracked {
		return err
	}
	_, err := tx.Exec(`INSERT OR IGNORE INTO draft_send_decisions(agent_id,request_id,decision,created_at) VALUES(?,?,'accepted',?)`, agentID, requestID, formatTime(time.Now().UTC()))
	return err
}

// RecordDraftSendRefusal compares and sets a terminal refusal for an exact
// draft-tracked request ID. If admission already won, the accepted decision is
// returned unchanged.
func (s *Store) RecordDraftSendRefusal(agentID, requestID, reason string) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var decision string
	err = tx.QueryRow(`SELECT decision FROM draft_send_decisions WHERE agent_id=? AND request_id=?`, agentID, requestID).Scan(&decision)
	if err == nil {
		return decision, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	_, err = chatMessageReceipt(tx, agentID, requestID)
	if err == nil {
		return "accepted", nil
	}
	if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	if _, err := tx.Exec(`INSERT INTO draft_send_decisions(agent_id,request_id,decision,reason,created_at) VALUES(?,?,'refused',?,?)`, agentID, requestID, reason, formatTime(time.Now().UTC())); err != nil {
		return "", err
	}
	return "refused", tx.Commit()
}

// DraftSendDecision reports accepted, refused or unresolved for an exact
// draft-tracked request without side effects.
func (s *Store) DraftSendDecision(agentID, requestID string) (string, error) {
	var decision string
	err := s.db.QueryRow(`SELECT decision FROM draft_send_decisions WHERE agent_id=? AND request_id=?`, agentID, requestID).Scan(&decision)
	if err == nil {
		return decision, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return "unresolved", nil
}

const recoveryPage = `SELECT rowid,` + attachmentReceiptColumns + ` FROM attachment_receipts AS source
WHERE agent_id=? AND ` + recoveryOffered

const recoveryPageOrder = ` ORDER BY rowid ASC LIMIT ?`

// AttachmentRecoveries pages the conversation's recoverable receipts newest
// first (TS-03.R99). The cursor is the last row's opaque position; zero starts
// at the newest.
func (s *Store) AttachmentRecoveries(agentID string, cursor int64, limit int) ([]AttachmentReceipt, int64, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	query := recoveryPage
	args := []any{agentID}
	if cursor != 0 {
		// The partial index stores rowid after agent_id. A range bound lets
		// SQLite seek to this page without walking earlier offers.
		query += ` AND rowid>?`
		args = append(args, cursor)
	}
	rows, err := s.db.Query(query+recoveryPageOrder, append(args, limit+1)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AttachmentReceipt{}
	positions := []int64{}
	for rows.Next() {
		var position int64
		var r AttachmentReceipt
		if err := rows.Scan(append([]any{&position}, receiptScanTargets(&r)...)...); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
		positions = append(positions, position)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	next := int64(0)
	if len(out) > limit {
		out = out[:limit]
		next = positions[limit-1]
	}
	return out, next, nil
}
