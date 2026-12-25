package state

import (
	"encoding/json"
	"time"
)

// QuestionDispatchOwner identifies a process group and generation whose
// queued steering could still target the native session. It survives receipt
// settlement as unknown and deletion of the running row.
type QuestionDispatchOwner struct {
	Generation, ProviderScope string
	PID                       int
	Birth                     ProcessProof
}

type QuestionReuseFence struct {
	AgentID, RequestID string
	Owner              QuestionDispatchOwner
}

func (s *Store) ClaimQuestionInput(r AttachmentReceipt, questionID, turnID string) (bool, error) {
	res, err := s.db.Exec(`INSERT INTO attachment_receipts
(agent_id,request_id,payload_hash,message_json,action,delivery,updated_at,claim_turn_id,question_id)
VALUES(?,?,?,?,?,'claimed',?,?,?)
ON CONFLICT(agent_id,question_id) WHERE question_id IS NOT NULL AND delivery<>'failed' DO NOTHING`,
		r.AgentID, r.RequestID, r.PayloadHash, r.MessageJSON, r.Action, formatTime(time.Now().UTC()), turnID, questionID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) MarkQuestionDispatch(agentID, requestID, nativeSession string, owner QuestionDispatchOwner) (bool, error) {
	raw, err := json.Marshal(owner)
	if err != nil {
		return false, err
	}
	return s.chatTransition(`UPDATE attachment_receipts
SET delivery='writing',question_native_session=?,question_dispatch_owner=?,updated_at=?
WHERE agent_id=? AND request_id=? AND question_id IS NOT NULL AND delivery='claimed'`,
		nativeSession, string(raw), formatTime(time.Now().UTC()), agentID, requestID)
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
	rows, err := s.db.Query(`SELECT agent_id,request_id,question_dispatch_owner FROM attachment_receipts
WHERE question_native_session=? AND question_dispatch_owner IS NOT NULL`, nativeSession)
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
