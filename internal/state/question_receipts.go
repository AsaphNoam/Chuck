package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrQuestionCleanupPending = errors.New("state: question dispatch retirement is still pending")
	ErrQuestionQueuePending   = errors.New("state: queued chat input owns next turn")
)

// QuestionDispatchOwner identifies a process group and generation whose
// queued steering could still target the native session. It survives receipt
// settlement as unknown and deletion of the running row.
type QuestionDispatchOwner struct {
	Generation, ProviderScope string
	PID                       int
	Birth                     ProcessProof
	GroupQualified            bool
}

type QuestionReuseFence struct {
	AgentID, RequestID string
	Owner              QuestionDispatchOwner
}

// QuestionInputOutcome reconciles a question whose resolution event could
// not be committed before the live generation ended.
func (s *Store) QuestionInputOutcome(agentID, questionID string) (AttachmentReceipt, error) {
	var receipt AttachmentReceipt
	err := s.db.QueryRow(`SELECT delivery,request_id,original_json FROM attachment_receipts
WHERE agent_id=? AND question_id=? AND delivery IN ('submitted','writing','unknown')
ORDER BY rowid DESC LIMIT 1`, agentID, questionID).Scan(&receipt.Delivery, &receipt.RequestID, &receipt.OriginalJSON)
	return receipt, err
}

// QuestionForPrompt identifies an older journal prompt using its exact
// receipt. A normal prompt's receipt has no question provenance.
func (s *Store) QuestionForPrompt(agentID, requestID string) (string, error) {
	var questionID string
	err := s.receipts.QueryRow(`SELECT question_id FROM attachment_receipts
WHERE agent_id=? AND request_id=? AND question_id IS NOT NULL AND action='prompt'`, agentID, requestID).Scan(&questionID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return questionID, err
}

func (s *Store) ClaimQuestionInput(ctx context.Context, r AttachmentReceipt, questionID, turnID string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := decideTurnAdmission(tx, TurnAdmissionRequest{AgentID: r.AgentID, Check: AdmitQuotaUnassigned}); err != nil {
		return false, err
	}
	if r.Action == "prompt" {
		quota, err := decideTurnAdmission(tx, TurnAdmissionRequest{AgentID: r.AgentID, Check: AdmitWithQuotaGate})
		if err != nil {
			return false, err
		}
		if !quota.Allowed {
			return false, ErrQuotaConflict
		}
		if _, err := chatQueueHead(tx, r.AgentID); err == nil {
			return false, ErrQuestionQueuePending
		} else if !errors.Is(err, ErrNotFound) {
			return false, err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO attachment_receipts
(agent_id,request_id,payload_hash,message_json,original_json,action,delivery,updated_at,claim_turn_id,question_id,index_pending)
VALUES(?,?,?,?,?,?,'claimed',?,?,?,?)
ON CONFLICT(agent_id,question_id) WHERE question_id IS NOT NULL AND delivery<>'failed' DO NOTHING`,
		r.AgentID, r.RequestID, r.PayloadHash, r.MessageJSON, r.OriginalJSON, r.Action, formatTime(time.Now().UTC()), turnID, questionID, r.Action == "prompt")
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) MarkQuestionDispatch(ctx context.Context, agentID, requestID, nativeSession string, owner QuestionDispatchOwner) (bool, error) {
	raw, err := json.Marshal(owner)
	if err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE attachment_receipts
SET delivery='writing',question_native_session=?,question_dispatch_owner=?,updated_at=?
WHERE agent_id=? AND request_id=? AND question_id IS NOT NULL AND delivery='claimed'`,
		nativeSession, string(raw), formatTime(time.Now().UTC()), agentID, requestID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// SettleQuestionInput can clear the reuse fence only when the runtime proved
// the frame could not execute later. An unknown answer can still own a fence.
func (s *Store) SettleQuestionInput(agentID, requestID, delivery string, drained bool) (bool, error) {
	return s.chatTransition(`UPDATE attachment_receipts SET delivery=?,updated_at=?,
question_dispatch_owner=CASE WHEN ? THEN NULL ELSE question_dispatch_owner END
WHERE agent_id=? AND request_id=? AND question_id IS NOT NULL AND delivery IN ('claimed','writing')`,
		delivery, formatTime(time.Now().UTC()), drained, agentID, requestID)
}

func (s *Store) QuestionReuseFences(nativeSession string) ([]QuestionReuseFence, error) {
	return s.questionReuseFences("question_native_session", nativeSession)
}

func (s *Store) AgentQuestionReuseFences(agentID string) ([]QuestionReuseFence, error) {
	return s.questionReuseFences("agent_id", agentID)
}

func (s *Store) questionReuseFences(key, value string) ([]QuestionReuseFence, error) {
	rows, err := s.db.Query(`SELECT agent_id,request_id,question_dispatch_owner FROM attachment_receipts
WHERE `+key+`=? AND question_dispatch_owner IS NOT NULL`, value)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QuestionReuseFence
	for rows.Next() {
		var fence QuestionReuseFence
		var raw []byte
		if err := rows.Scan(&fence.AgentID, &fence.RequestID, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &fence.Owner); err != nil {
			return nil, err
		}
		out = append(out, fence)
	}
	return out, rows.Err()
}

func (s *Store) ClearQuestionReuseFence(fence QuestionReuseFence) error {
	raw, err := json.Marshal(fence.Owner)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE attachment_receipts SET question_dispatch_owner=NULL
WHERE agent_id=? AND request_id=? AND question_dispatch_owner=?`, fence.AgentID, fence.RequestID, string(raw))
	return err
}
