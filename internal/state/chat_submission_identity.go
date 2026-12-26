package state

import "errors"

// ErrChatSubmissionConflict means another chat submission owns the request ID.
var ErrChatSubmissionConflict = errors.New("request id already belongs to different content")

// ChatMessageReceipt reads ordinary Send and typed Steer replays. A local
// Send now admission takes precedence over an imported assignment receipt.
func (s *Store) ChatMessageReceipt(agentID, requestID string) (AttachmentReceipt, error) {
	return chatMessageReceipt(s.db, agentID, requestID)
}

func chatMessageReceipt(q rowQuerier, agentID, requestID string) (AttachmentReceipt, error) {
	rec, err := acceptedAttachmentReceipt(q, agentID, requestID)
	// A move transfers delivery ownership. Command replay at the source
	// remains valid, while the successor can already own this ID locally.
	imported := err == nil && rec.SourceAgentID != "" && rec.AgentID == agentID
	if imported || errors.Is(err, ErrNotFound) {
		if err := checkChatMessageID(q, agentID, requestID); err != nil {
			return AttachmentReceipt{}, err
		}
	}
	return rec, err
}

func checkChatMessageID(q rowQuerier, agentID, requestID string) error {
	var exists bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM chat_queue_admissions WHERE agent_id=? AND request_id=?)`,
		agentID, requestID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrChatSubmissionConflict
	}
	return nil
}

// CheckSendNowID recognizes both local reservations and accepted receipts
// moved to an assignment successor. The claim repeats this check in its
// write transaction.
func (s *Store) CheckSendNowID(agentID, requestID string) error {
	return checkSendNowID(s.db, agentID, requestID)
}

func checkSendNowID(q rowQuerier, agentID, requestID string) error {
	var exists bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM attachment_receipts
WHERE (request_id=? AND (agent_id=? OR source_agent_id=?))
   OR (agent_id=? AND recovery_attempt_id=? AND recovery_attempt_id<>''))`,
		requestID, agentID, agentID, agentID, requestID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrChatSubmissionConflict
	}
	return nil
}
