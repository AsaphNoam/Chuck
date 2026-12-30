package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

const sideChatContextSchema = `
ALTER TABLE attachment_receipts ADD COLUMN input_kind TEXT NOT NULL DEFAULT '';
CREATE TABLE side_chat_context (
  child_agent_id TEXT PRIMARY KEY REFERENCES agents(agent_id),
  generation TEXT NOT NULL DEFAULT '',
  turn_id TEXT NOT NULL DEFAULT '',
  native_session TEXT NOT NULL,
  child_revision INTEGER NOT NULL,
  examined_seq INTEGER NOT NULL,
  revisit_seq INTEGER NOT NULL,
  unresolved_json TEXT NOT NULL DEFAULT '{}',
  gap_from INTEGER NOT NULL,
  gap_through INTEGER NOT NULL,
  observed_at TEXT NOT NULL
);
CREATE TABLE side_chat_context_turns (
  child_agent_id TEXT PRIMARY KEY REFERENCES agents(agent_id),
  generation TEXT NOT NULL,
  turn_id TEXT NOT NULL,
  request_id TEXT NOT NULL,
  native_session TEXT NOT NULL,
  child_revision INTEGER NOT NULL,
  parent_revision INTEGER NOT NULL,
  link_version INTEGER NOT NULL,
  examined_seq INTEGER NOT NULL,
  revisit_seq INTEGER NOT NULL,
  unresolved_json TEXT NOT NULL DEFAULT '{}',
  gap_from INTEGER NOT NULL,
  gap_through INTEGER NOT NULL,
  observed_at TEXT NOT NULL,
  claimed INTEGER NOT NULL DEFAULT 0,
  status_check INTEGER NOT NULL DEFAULT 0,
  status_fingerprint TEXT NOT NULL DEFAULT ''
);
CREATE TABLE side_chat_status_answers (
  child_agent_id TEXT PRIMARY KEY REFERENCES agents(agent_id),
  generation TEXT NOT NULL,
  turn_id TEXT NOT NULL,
  request_id TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  child_revision INTEGER NOT NULL,
  native_session TEXT NOT NULL
);
CREATE TABLE side_chat_context_commands (
  child_agent_id TEXT NOT NULL REFERENCES agents(agent_id),
  command_id TEXT NOT NULL,
  operation TEXT NOT NULL,
  payload TEXT NOT NULL,
  result TEXT NOT NULL,
  PRIMARY KEY(child_agent_id, command_id)
);
CREATE TABLE side_chat_status_requests (
  child_agent_id TEXT PRIMARY KEY REFERENCES agents(agent_id),
  request_id TEXT NOT NULL,
  link_version INTEGER NOT NULL
);
CREATE TRIGGER side_chat_settle_context AFTER UPDATE OF state ON turn_budget
WHEN OLD.state = 'running' AND NEW.state = 'ended'
BEGIN
  INSERT INTO side_chat_context
  SELECT p.child_agent_id, p.generation, p.turn_id, p.native_session, p.child_revision, p.examined_seq,
         p.revisit_seq, p.unresolved_json, p.gap_from, p.gap_through, p.observed_at
    FROM side_chat_context_turns p JOIN side_chat_links l USING(child_agent_id)
   WHERE p.child_agent_id=NEW.agent_id AND p.generation=NEW.generation AND p.turn_id=NEW.turn_id
     AND p.claimed=1 AND NEW.outcome='completed' AND l.active=1
     AND l.parent_revision=p.parent_revision
     AND p.parent_revision=(SELECT COALESCE(MAX(revision),0) FROM edit_transitions
                            WHERE agent_id=l.parent_agent_id AND phase IN ('committing','committed'))
     AND p.child_revision=(SELECT COALESCE(MAX(revision),0) FROM edit_transitions
                           WHERE agent_id=l.child_agent_id AND phase IN ('committing','committed'))
     AND EXISTS(SELECT 1 FROM running r WHERE r.agent_id=NEW.agent_id
                 AND r.generation=p.generation AND r.session_id=p.native_session)
  ON CONFLICT(child_agent_id) DO UPDATE SET generation=excluded.generation, turn_id=excluded.turn_id, native_session=excluded.native_session,
    child_revision=excluded.child_revision, examined_seq=excluded.examined_seq,
    revisit_seq=excluded.revisit_seq, unresolved_json=excluded.unresolved_json, gap_from=excluded.gap_from,
    gap_through=excluded.gap_through, observed_at=excluded.observed_at;
  UPDATE side_chat_links SET covered_seq=(SELECT examined_seq FROM side_chat_context WHERE child_agent_id=NEW.agent_id)
   WHERE child_agent_id=NEW.agent_id AND active=1
     AND EXISTS(SELECT 1 FROM side_chat_context_turns p JOIN side_chat_context c USING(child_agent_id)
      WHERE p.child_agent_id=NEW.agent_id AND p.generation=NEW.generation AND p.turn_id=NEW.turn_id
        AND p.claimed=1 AND NEW.outcome='completed' AND c.generation=p.generation AND c.turn_id=p.turn_id);
  INSERT INTO side_chat_status_answers
  SELECT p.child_agent_id, p.generation, p.turn_id, p.request_id, p.status_fingerprint, p.child_revision, p.native_session
    FROM side_chat_context_turns p JOIN side_chat_links l USING(child_agent_id)
    JOIN side_chat_context c USING(child_agent_id)
   WHERE p.child_agent_id=NEW.agent_id AND p.generation=NEW.generation AND p.turn_id=NEW.turn_id
     AND p.claimed=1 AND NEW.outcome='completed' AND p.status_fingerprint<>''
     AND l.active=1 AND l.follow_enabled=1 AND l.link_version=p.link_version
     AND c.generation=p.generation AND c.turn_id=p.turn_id
  ON CONFLICT(child_agent_id) DO UPDATE SET generation=excluded.generation, turn_id=excluded.turn_id,
     request_id=excluded.request_id, fingerprint=excluded.fingerprint, child_revision=excluded.child_revision, native_session=excluded.native_session;
  DELETE FROM side_chat_status_requests WHERE child_agent_id=NEW.agent_id AND request_id=NEW.origin_id
    AND NEW.outcome IN ('not_started','process_ended');
  DELETE FROM side_chat_context_turns WHERE child_agent_id=NEW.agent_id
    AND generation=NEW.generation AND turn_id=NEW.turn_id;
END;
CREATE TRIGGER side_chat_cancel_status AFTER UPDATE OF link_version ON side_chat_links
WHEN NEW.link_version<>OLD.link_version
BEGIN
  UPDATE side_chat_context_commands SET result=json_set(result,'$.phase','cancelled','$.reason','Status was cancelled when the link changed.')
    WHERE child_agent_id=NEW.child_agent_id AND operation='status'
      AND json_extract(result,'$.phase')='pending'
      AND json_extract(result,'$.request_id')=(SELECT request_id FROM side_chat_status_requests WHERE child_agent_id=NEW.child_agent_id)
      AND NOT EXISTS(SELECT 1 FROM side_chat_context_turns p WHERE p.child_agent_id=NEW.child_agent_id
        AND p.request_id=json_extract(result,'$.request_id') AND p.claimed=1);
  UPDATE attachment_receipts SET delivery='released'
    WHERE agent_id=NEW.child_agent_id AND delivery IN ('prepared','held')
      AND request_id=(SELECT request_id FROM side_chat_status_requests WHERE child_agent_id=NEW.child_agent_id);
  DELETE FROM side_chat_status_requests WHERE child_agent_id=NEW.child_agent_id;
  DELETE FROM side_chat_status_answers WHERE child_agent_id=NEW.child_agent_id;
END;
`

var ErrSideChatContextChanged = errors.New("side chat: parent context changed")

const SideChatStatusKind = "side_chat_status"

type SideChatStatusResult struct {
	Phase      string `json:"phase"`
	RequestID  string `json:"request_id,omitempty"`
	AnswerSeq  int64  `json:"answer_seq,omitempty"`
	ObservedAt string `json:"evidence_at,omitempty"`
	AnsweredAt string `json:"answered_at,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type SideChatStatusAnswer struct {
	RequestID, Fingerprint, NativeSession string
	ChildRevision                         int64
}

func (s *Store) ReadSideChatStatusAnswer(child string) (a SideChatStatusAnswer, err error) {
	err = s.db.QueryRow(`SELECT request_id,fingerprint,native_session,child_revision FROM side_chat_status_answers
WHERE child_agent_id=?`, child).Scan(&a.RequestID, &a.Fingerprint, &a.NativeSession, &a.ChildRevision)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

func readSideChatCommand(db rowQuerier, child, command, operation, payload string, result any) (bool, error) {
	var kind, input, output string
	err := db.QueryRow(`SELECT operation,payload,result FROM side_chat_context_commands
WHERE child_agent_id=? AND command_id=?`, child, command).Scan(&kind, &input, &output)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if kind != operation || input != payload {
		return false, ErrSideChatContextChanged
	}
	return true, json.Unmarshal([]byte(output), result)
}

func writeSideChatCommand(tx *sql.Tx, child, command, operation, payload string, result any) error {
	out, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO side_chat_context_commands VALUES(?,?,?,?,?)`,
		child, command, operation, payload, string(out))
	return err
}

func (s *Store) ReadSideChatFollowCommand(child, command, operation, payload string) (link SideChatLink, found bool, err error) {
	found, err = readSideChatCommand(s.db, child, command, operation, payload, &link)
	return
}

func (s *Store) SetSideChatFollow(child, command, operation, payload string, version, revision int64, enabled bool) (SideChatLink, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return SideChatLink{}, err
	}
	defer tx.Rollback()
	var result SideChatLink
	if found, err := readSideChatCommand(tx, child, command, operation, payload, &result); found || err != nil {
		return result, err
	}
	link, err := scanSideChatLink(tx.QueryRow(`SELECT `+sideChatLinkColumns+` FROM side_chat_links WHERE child_agent_id=?`, child))
	if err != nil {
		return link, err
	}
	if !link.Active || link.LinkVersion != version {
		return link, ErrSideChatContextChanged
	}
	if operation == "accept-revision" {
		var current int64
		err := tx.QueryRow(`SELECT COALESCE(MAX(revision),0) FROM edit_transitions WHERE agent_id=?
AND phase IN ('committing','committed') AND NOT EXISTS(SELECT 1 FROM edit_transitions WHERE agent_id=? AND `+openEditPredicate+`)`,
			link.ParentAgentID, link.ParentAgentID).Scan(&current)
		if err != nil {
			return link, err
		}
		if current != revision || revision == link.ParentRevision {
			return link, ErrSideChatContextChanged
		}
		link.ParentRevision, link.CoveredSeq = revision, 0
		if _, err := tx.Exec(`DELETE FROM side_chat_context WHERE child_agent_id=?`, child); err != nil {
			return link, err
		}
	}
	if link.FollowEnabled != enabled || operation == "accept-revision" {
		link.LinkVersion++
		link.FollowEnabled = enabled
		if _, err := tx.Exec(`UPDATE side_chat_links SET follow_enabled=?,link_version=?,parent_revision=?,covered_seq=?
WHERE child_agent_id=?`, enabled, link.LinkVersion, link.ParentRevision, link.CoveredSeq, child); err != nil {
			return link, err
		}
	}
	if err := writeSideChatCommand(tx, child, command, operation, payload, link); err != nil {
		return link, err
	}
	return link, tx.Commit()
}

func (s *Store) ReadSideChatStatusCommand(child, command, payload string) (result SideChatStatusResult, found bool, err error) {
	found, err = readSideChatCommand(s.db, child, command, "status", payload, &result)
	return
}

// ReserveSideChatStatus adopts a cached answer or creates one typed ordinary
// input receipt, including command replay and sharing an outstanding request.
func (s *Store) ReserveSideChatStatus(link SideChatLink, command, payload, request, message string, cached SideChatStatusResult) (SideChatStatusResult, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return SideChatStatusResult{}, false, err
	}
	defer tx.Rollback()
	var result SideChatStatusResult
	child := link.ChildAgentID
	if found, err := readSideChatCommand(tx, child, command, "status", payload, &result); found || err != nil {
		return result, false, err
	}
	var current bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM side_chat_links l WHERE child_agent_id=? AND active=1
AND follow_enabled=1 AND link_version=? AND parent_revision=(SELECT COALESCE(MAX(revision),0) FROM edit_transitions
  WHERE agent_id=l.parent_agent_id AND phase IN ('committing','committed')))`, child, link.LinkVersion).Scan(&current); err != nil {
		return result, false, err
	}
	if !current {
		return result, false, ErrSideChatContextChanged
	}
	err = tx.QueryRow(`SELECT q.request_id FROM side_chat_status_requests q
JOIN attachment_receipts a ON a.agent_id=q.child_agent_id AND a.request_id=q.request_id
WHERE q.child_agent_id=? AND (a.delivery IN ('prepared','held','claimed','writing','submitted')
OR EXISTS(SELECT 1 FROM turn_budget t WHERE t.agent_id=q.child_agent_id AND t.origin_id=q.request_id AND t.state='running'))`, child).Scan(&result.RequestID)
	scheduled := false
	switch {
	case err == nil:
		result.Phase = "pending"
	case !errors.Is(err, sql.ErrNoRows):
		return result, false, err
	case cached.AnswerSeq != 0:
		var retained bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM side_chat_status_answers a
JOIN sessions s ON s.agent_id=a.child_agent_id AND s.last_session_id=a.native_session
WHERE a.child_agent_id=? AND a.request_id=?
  AND a.child_revision=(SELECT COALESCE(MAX(revision),0) FROM edit_transitions
    WHERE agent_id=a.child_agent_id AND phase IN ('committing','committed'))
  AND NOT EXISTS(SELECT 1 FROM edit_transitions WHERE agent_id=a.child_agent_id AND `+openEditPredicate+`))`,
			child, cached.RequestID).Scan(&retained)
		if err != nil {
			return result, false, err
		}
		if !retained {
			return result, false, ErrSideChatContextChanged
		}
		result = cached
	default:
		if _, err := tx.Exec(`INSERT INTO side_chat_status_requests VALUES(?,?,?)
ON CONFLICT(child_agent_id) DO UPDATE SET request_id=excluded.request_id,link_version=excluded.link_version`,
			child, request, link.LinkVersion); err != nil {
			return result, false, err
		}
		if _, err := tx.Exec(`INSERT INTO attachment_receipts(agent_id,request_id,payload_hash,message_json,action,delivery,updated_at,input_kind)
VALUES(?,?,?,?,'prompt','prepared',?,?)`, child, request, request, message, formatTime(timeNow()), SideChatStatusKind); err != nil {
			return result, false, err
		}
		result = SideChatStatusResult{Phase: "pending", RequestID: request}
		scheduled = true
	}
	if err := writeSideChatCommand(tx, child, command, "status", payload, result); err != nil {
		return result, false, err
	}
	return result, scheduled, tx.Commit()
}

func (s *Store) SetSideChatStatusResult(child, request string, result SideChatStatusResult) error {
	out, err := json.Marshal(result)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE side_chat_context_commands SET result=?
WHERE child_agent_id=? AND operation='status' AND json_extract(result,'$.request_id')=?
AND json_extract(result,'$.phase')='pending'`, string(out), child, request); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM side_chat_status_requests WHERE child_agent_id=? AND request_id=?`, child, request); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) LatestSideChatStatus(child, version string) (result SideChatStatusResult, err error) {
	var raw string
	err = s.db.QueryRow(`SELECT CASE
  WHEN c.payload=? OR json_extract(c.result,'$.phase') IN ('cancelled','completed') THEN c.result
  WHEN json_extract(c.result,'$.phase')='pending' AND EXISTS(
    SELECT 1 FROM side_chat_context_turns p
    WHERE p.child_agent_id=c.child_agent_id AND p.claimed=1 AND p.request_id=json_extract(c.result,'$.request_id')
  ) THEN json_set(c.result,'$.phase','running')
  ELSE '{}' END
FROM side_chat_context_commands c
WHERE c.child_agent_id=? AND c.operation='status' AND CAST(c.payload AS INTEGER)<=CAST(? AS INTEGER)
ORDER BY c.rowid DESC LIMIT 1`, version, child, version).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	err = json.Unmarshal([]byte(raw), &result)
	return result, err
}

func (s *Store) CancelSideChatStatus(child, command, payload, request string, version int64) (SideChatStatusResult, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return SideChatStatusResult{}, err
	}
	defer tx.Rollback()
	var result SideChatStatusResult
	if found, err := readSideChatCommand(tx, child, command, "cancel-status", payload, &result); found || err != nil {
		return result, err
	}
	res, err := tx.Exec(`DELETE FROM side_chat_status_requests
WHERE child_agent_id=? AND request_id=? AND link_version=?
AND NOT EXISTS(SELECT 1 FROM side_chat_context_turns p WHERE p.child_agent_id=? AND p.request_id=? AND p.claimed=1)`,
		child, request, version, child, request)
	if err != nil {
		return result, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return result, err
	} else if n == 0 {
		return result, ErrSideChatContextChanged
	}
	if _, err := tx.Exec(`UPDATE attachment_receipts SET delivery='released',manual_admission_request_id=''
WHERE agent_id=? AND request_id=? AND delivery IN ('prepared','held')`, child, request); err != nil {
		return result, err
	}
	result = SideChatStatusResult{Phase: "cancelled", RequestID: request}
	raw, _ := json.Marshal(result)
	if _, err := tx.Exec(`UPDATE side_chat_context_commands SET result=?
WHERE child_agent_id=? AND operation='status' AND json_extract(result,'$.request_id')=?
AND json_extract(result,'$.phase')='pending'`, string(raw), child, request); err != nil {
		return result, err
	}
	if err := writeSideChatCommand(tx, child, command, "cancel-status", payload, result); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func (s *Store) SideChatStatusPending(child string) (string, error) {
	var request string
	err := s.db.QueryRow(`SELECT q.request_id FROM side_chat_status_requests q
JOIN attachment_receipts a ON a.agent_id=q.child_agent_id AND a.request_id=q.request_id
WHERE q.child_agent_id=? AND (a.delivery IN ('prepared','held','claimed','writing','submitted')
OR EXISTS(SELECT 1 FROM turn_budget t WHERE t.agent_id=q.child_agent_id AND t.origin_id=q.request_id AND t.state='running'))`, child).Scan(&request)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return request, err
}

func (s *Store) ReleasePreparedSideChatStatus(child, request string) (bool, error) {
	return s.chatTransition(`UPDATE attachment_receipts SET delivery='released' WHERE agent_id=? AND request_id=?
AND delivery='prepared' AND input_kind='side_chat_status'`, child, request)
}

// SideChatPosition contains only durable evidence locators and destination binding.
type SideChatPosition struct {
	NativeSession string `json:"-"`
	ChildRevision int64  `json:"-"`
	ExaminedSeq   int64  `json:"examined_seq"`
	RevisitSeq    int64  `json:"-"`
	Unresolved    string `json:"-"`
	GapFrom       int64  `json:"gap_from,omitempty"`
	GapThrough    int64  `json:"gap_through,omitempty"`
	ObservedAt    string `json:"observed_at,omitempty"`
}

func (s *Store) ReadSideChatPosition(child string) (p SideChatPosition, err error) {
	err = s.db.QueryRow(`SELECT native_session,child_revision,examined_seq,revisit_seq,unresolved_json,gap_from,gap_through,observed_at
FROM side_chat_context WHERE child_agent_id=?`, child).Scan(&p.NativeSession, &p.ChildRevision, &p.ExaminedSeq, &p.RevisitSeq, &p.Unresolved, &p.GapFrom, &p.GapThrough, &p.ObservedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

// BindInitialSideChatPosition is called in the same transaction that publishes
// the link and destination session. Only a verified native cut supplies coverage.
func BindInitialSideChatPosition(tx *sql.Tx, child, nativeSession string, coveredSeq int64) error {
	var observed string
	if coveredSeq > 0 {
		observed = formatTime(time.Now().UTC())
	}
	_, err := tx.Exec(`INSERT INTO side_chat_context
(child_agent_id,native_session,child_revision,examined_seq,revisit_seq,gap_from,gap_through,observed_at) VALUES(?,?,0,?,0,0,0,?)`,
		child, nativeSession, coveredSeq, observed)
	return err
}

// BindInitialSideChatStatus makes the creation command own the first typed
// Status input under the same transaction as the first prepared receipt.
func BindInitialSideChatStatus(tx *sql.Tx, child, command string) error {
	if _, err := tx.Exec(`UPDATE attachment_receipts SET input_kind=? WHERE agent_id=? AND request_id=? AND delivery='prepared'`,
		SideChatStatusKind, child, command); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO side_chat_status_requests VALUES(?,?,1)`, child, command); err != nil {
		return err
	}
	return writeSideChatCommand(tx, child, command, "status", "1", SideChatStatusResult{Phase: "pending", RequestID: command})
}

type SideChatContextTurn struct {
	SideChatPosition
	Child, Generation, Turn, RequestID string
	ParentRevision, LinkVersion        int64
	StatusFingerprint                  string
	StatusCheck                        bool
}

func (s *Store) PrepareSideChatContext(p SideChatContextTurn) error {
	_, err := s.db.Exec(`INSERT INTO side_chat_context_turns
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,?,?) ON CONFLICT(child_agent_id) DO UPDATE SET
generation=excluded.generation,turn_id=excluded.turn_id,request_id=excluded.request_id,
native_session=excluded.native_session,child_revision=excluded.child_revision,parent_revision=excluded.parent_revision,
link_version=excluded.link_version,examined_seq=excluded.examined_seq,revisit_seq=excluded.revisit_seq,unresolved_json=excluded.unresolved_json,
gap_from=excluded.gap_from,gap_through=excluded.gap_through,observed_at=excluded.observed_at,
claimed=0,status_check=excluded.status_check,status_fingerprint=excluded.status_fingerprint`,
		p.Child, p.Generation, p.Turn, p.RequestID, p.NativeSession, p.ChildRevision, p.ParentRevision,
		p.LinkVersion, p.ExaminedSeq, p.RevisitSeq, p.Unresolved, p.GapFrom, p.GapThrough, p.ObservedAt, p.StatusCheck, p.StatusFingerprint)
	return err
}

func (s *Store) ClaimSideChatContext(child, generation, turn string) error {
	ok, err := s.chatTransition(`UPDATE side_chat_context_turns AS p SET claimed=1
WHERE child_agent_id=? AND generation=? AND turn_id=? AND claimed=0
AND EXISTS(SELECT 1 FROM side_chat_links l JOIN agents parent ON parent.agent_id=l.parent_agent_id
  JOIN agents child ON child.agent_id=l.child_agent_id WHERE l.child_agent_id=p.child_agent_id
  AND l.active=1 AND l.follow_enabled=1 AND l.link_version=p.link_version AND l.parent_revision=p.parent_revision
  AND child.project=l.project AND parent.project=l.project AND child.interface='chat' AND parent.interface='chat'
  AND child.archived=0 AND parent.archived=0
  AND p.parent_revision=(SELECT COALESCE(MAX(revision),0) FROM edit_transitions
    WHERE agent_id=l.parent_agent_id AND phase IN ('committing','committed'))
  AND NOT EXISTS(SELECT 1 FROM edit_transitions WHERE agent_id=l.parent_agent_id AND `+openEditPredicate+`))
AND p.child_revision=(SELECT COALESCE(MAX(revision),0) FROM edit_transitions
    WHERE agent_id=p.child_agent_id AND phase IN ('committing','committed'))
AND EXISTS(SELECT 1 FROM running r WHERE r.agent_id=p.child_agent_id AND r.generation=p.generation AND r.session_id=p.native_session)
AND EXISTS(SELECT 1 FROM turn_budget t WHERE t.agent_id=p.child_agent_id AND t.generation=p.generation
  AND t.turn_id=p.turn_id AND t.state='running')
AND (p.status_check=0 OR EXISTS(SELECT 1 FROM side_chat_status_requests q
  WHERE q.child_agent_id=p.child_agent_id AND q.request_id=p.request_id AND q.link_version=p.link_version))`,
		child, generation, turn)
	if err == nil && !ok {
		return ErrSideChatContextChanged
	}
	return err
}

func (s *Store) HasPendingSideChatContext(child string) (bool, error) {
	var pending bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM side_chat_context_turns p JOIN turn_budget t
ON t.agent_id=p.child_agent_id AND t.generation=p.generation AND t.turn_id=p.turn_id
WHERE p.child_agent_id=? AND t.state='running')`, child).Scan(&pending)
	return pending, err
}
