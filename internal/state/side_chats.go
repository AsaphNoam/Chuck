package state

import (
	"database/sql"
	"errors"
)

type SideChatLink struct {
	ChildAgentID   string `json:"child_agent_id"`
	ParentAgentID  string `json:"parent_agent_id"`
	Project        string `json:"project"`
	Route          string `json:"route"`
	Active         bool   `json:"active"`
	FollowEnabled  bool   `json:"follow_enabled"`
	LinkVersion    int64  `json:"link_version"`
	ParentRevision int64  `json:"parent_revision"`
	CoveredSeq     int64  `json:"covered_seq"`
	SourceSeq      int64  `json:"source_seq"`
}

const sideChatLinkColumns = `child_agent_id,parent_agent_id,project,route,active,
follow_enabled,link_version,parent_revision,covered_seq,source_seq`

func scanSideChatLink(row interface{ Scan(...any) error }) (SideChatLink, error) {
	var link SideChatLink
	err := row.Scan(&link.ChildAgentID, &link.ParentAgentID, &link.Project, &link.Route,
		&link.Active, &link.FollowEnabled, &link.LinkVersion, &link.ParentRevision,
		&link.CoveredSeq, &link.SourceSeq)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return link, err
}

func (s *Store) ReadSideChatLink(childID string) (SideChatLink, error) {
	return scanSideChatLink(s.db.QueryRow(`SELECT `+sideChatLinkColumns+` FROM side_chat_links WHERE child_agent_id=?`, childID))
}

func (s *Store) ListSideChatLinks(parentID, after string, limit int) ([]SideChatLink, error) {
	rows, err := s.db.Query(`SELECT `+sideChatLinkColumns+` FROM side_chat_links
 WHERE parent_agent_id=? AND active=1 AND child_agent_id>? ORDER BY child_agent_id LIMIT ?`, parentID, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	links := make([]SideChatLink, 0)
	for rows.Next() {
		link, err := scanSideChatLink(rows)
		if err != nil {
			return nil, err
		}
		links = append(links, link)
	}
	return links, rows.Err()
}

var ErrSideChatConflict = errors.New("state: side chat command or parent changed")

type SideChatCreation struct {
	CommandID    string `json:"command_id"`
	ChildAgentID string `json:"child_agent_id"`
	Phase        string `json:"phase"`
	Reason       string `json:"reason,omitempty"`
	PayloadHash  string `json:"-"`
	InputKind    string `json:"-"`
	InputJSON    string `json:"-"`
}

func (s *Store) ReadSideChatCreation(parentID, commandID string) (SideChatCreation, error) {
	var c SideChatCreation
	c.CommandID = commandID
	err := s.db.QueryRow(`SELECT child_agent_id,phase,reason,payload_hash,input_kind,input_json FROM side_chat_creations
 WHERE parent_agent_id=? AND command_id=?`, parentID, commandID).
		Scan(&c.ChildAgentID, &c.Phase, &c.Reason, &c.PayloadHash, &c.InputKind, &c.InputJSON)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return c, err
}

func (s *Store) ReserveSideChat(parentID, commandID, hash, kind, input string) (SideChatCreation, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return SideChatCreation{}, err
	}
	defer tx.Rollback()
	if err := checkSideChatParent(tx, parentID); err != nil {
		return SideChatCreation{}, err
	}
	id, err := newAgentID(tx)
	if err != nil {
		return SideChatCreation{}, err
	}
	_, err = tx.Exec(`INSERT INTO side_chat_creations
 (parent_agent_id,command_id,child_agent_id,payload_hash,created_at,input_kind,input_json) VALUES (?,?,?,?,?,?,?)`,
		parentID, commandID, id, hash, formatTime(timeNow()), kind, input)
	if err != nil {
		return SideChatCreation{}, err
	}
	return SideChatCreation{CommandID: commandID, ChildAgentID: id, Phase: "allocating", PayloadHash: hash}, tx.Commit()
}

func checkSideChatParent(q rowQuerier, id string) error {
	var eligible bool
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM agents
 WHERE agent_id=? AND interface='chat' AND archived=0
 AND NOT EXISTS(SELECT 1 FROM side_chat_links WHERE child_agent_id=? AND active=1)
 AND NOT EXISTS(SELECT 1 FROM think_tank_members WHERE agent_id=?)
 AND NOT EXISTS(SELECT 1 FROM think_tanks WHERE judge_agent_id=?))`, id, id, id, id).Scan(&eligible)
	if err == nil && !eligible {
		return ErrSideChatConflict
	}
	return err
}

func (s *Store) CheckSideChatParent(id string) error { return checkSideChatParent(s.db, id) }

func (s *Store) MarkSideChatProcess(childID string, pid int, birth ProcessProof) error {
	return requireForkRow(s.db.Exec(`UPDATE side_chat_creations SET pid=?,process_birth_us=?,boot_id=?,start_ticks=?
 WHERE child_agent_id=? AND phase='allocating' AND pid=0`, pid, birth.UnixUS, birth.BootID, birth.StartTicks, childID))
}

func (s *Store) RecordSideChatSession(childID, sessionID string) error {
	return requireForkRow(s.db.Exec(`UPDATE side_chat_creations SET native_session_id=?
 WHERE child_agent_id=? AND phase='allocating' AND allocation_started=1 AND native_session_id=''
 AND NOT EXISTS(SELECT 1 FROM sessions WHERE last_session_id=?)
 AND NOT EXISTS(SELECT 1 FROM side_chat_creations WHERE native_session_id=?)`,
		sessionID, childID, sessionID, sessionID))
}

func (s *Store) SideChatOwnsUnpublishedSession(childID, sessionID string) bool {
	var owns bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM side_chat_creations
 WHERE child_agent_id=? AND native_session_id=? AND native_session_id<>'' AND phase='allocating' AND published=0)`,
		childID, sessionID).Scan(&owns)
	return err == nil && owns
}

func (s *Store) BeginSideChatAllocation(childID string) error {
	return requireForkRow(s.db.Exec(`UPDATE side_chat_creations SET allocation_started=1
 WHERE child_agent_id=? AND phase='allocating' AND allocation_started=0 AND pid<>0`, childID))
}

// RestartSideChatAllocation clears a refused native fork so the same reserved
// child can start from the transcript. It needs proof that the first attempt
// left no provider session; anything else stays uncertain (TS-17.R4).
func (s *Store) RestartSideChatAllocation(childID string, provenRefused bool) error {
	return requireForkRow(s.db.Exec(`UPDATE side_chat_creations SET allocation_started=0,native_session_id='',
 pid=0,process_birth_us=0,boot_id='',start_ticks=0
 WHERE child_agent_id=? AND phase='allocating' AND (allocation_started=0 OR ?)`, childID, provenRefused))
}

func (s *Store) FailSideChat(childID, reason string, provenRefused bool) error {
	return requireForkRow(s.db.Exec(`UPDATE side_chat_creations SET
 phase=CASE WHEN allocation_started=0 OR ? THEN 'refused' ELSE 'uncertain' END,reason=?
 WHERE child_agent_id=? AND phase='allocating'`, provenRefused, reason, childID))
}

func (s *Store) DismissSideChat(parentID, commandID string) error {
	return requireForkRow(s.db.Exec(`UPDATE side_chat_creations SET phase='dismissed',
 reason='A provider session may remain. Start again with a new command.'
 WHERE parent_agent_id=? AND command_id=? AND phase IN ('uncertain','dismissed')`, parentID, commandID))
}

func (s *Store) ReleasePreparedSideChatInput(childID, commandID string) error {
	_, err := s.db.Exec(`UPDATE attachment_receipts SET delivery='released',release_reason='unsent',updated_at=?
 WHERE agent_id=? AND request_id=? AND delivery='prepared'`, formatTime(timeNow()), childID, commandID)
	return err
}

func (s *Store) AcknowledgeSideChatAnnotation(childID, commandID string) error {
	_, err := s.db.Exec(`UPDATE side_chat_creations SET input_json='' WHERE
 child_agent_id=? AND command_id=? AND phase='published' AND input_kind='annotation'`, childID, commandID)
	return err
}

type SideChatPendingProcess struct {
	ChildAgentID string
	PID          int
	Birth        ProcessProof
}

func (s *Store) PendingSideChatProcesses() ([]SideChatPendingProcess, error) {
	rows, err := s.db.Query(`SELECT child_agent_id,pid,process_birth_us,boot_id,start_ticks
 FROM side_chat_creations WHERE phase='allocating' OR (phase<>'published' AND pid<>0)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pending []SideChatPendingProcess
	for rows.Next() {
		var p SideChatPendingProcess
		if err := rows.Scan(&p.ChildAgentID, &p.PID, &p.Birth.UnixUS, &p.Birth.BootID, &p.Birth.StartTicks); err != nil {
			return nil, err
		}
		pending = append(pending, p)
	}
	return pending, rows.Err()
}

func (s *Store) ClearSideChatProcess(childID string, pid int, birth ProcessProof) error {
	_, err := s.db.Exec(`UPDATE side_chat_creations SET pid=0,process_birth_us=0,boot_id='',start_ticks=0
 WHERE child_agent_id=? AND pid=? AND process_birth_us=? AND boot_id=? AND start_ticks=? AND phase<>'published'`,
		childID, pid, birth.UnixUS, birth.BootID, birth.StartTicks)
	return err
}

// PublishSideChat commits identity, relationship, index, runtime registration
// and the first input in the transaction owned by the private journal publisher.
func PublishSideChat(tx *sql.Tx, link SideChatLink, agent Agent, running RunningEntry, status Status, inputHash string) error {
	if err := checkSideChatParent(tx, link.ParentAgentID); err != nil {
		return err
	}
	var sameProjectAndGroup bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM agents WHERE agent_id=? AND project=? AND grp=?)
 AND NOT EXISTS(SELECT 1 FROM agents WHERE agent_id=?)`,
		link.ParentAgentID, agent.Project, agent.Group, agent.AgentID).Scan(&sameProjectAndGroup); err != nil {
		return err
	}
	if !sameProjectAndGroup || agent.Interface != "chat" {
		return ErrSideChatConflict
	}
	var command, input, kind string
	err := tx.QueryRow(`SELECT command_id,input_json,input_kind FROM side_chat_creations
 WHERE child_agent_id=? AND parent_agent_id=? AND native_session_id=? AND phase='allocating'`,
		agent.AgentID, link.ParentAgentID, running.SessionID).Scan(&command, &input, &kind)
	if err != nil {
		return err
	}
	if err := writeAgent(tx, agent); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO side_chat_links
 (child_agent_id,parent_agent_id,project,route,parent_revision,covered_seq,source_seq) VALUES (?,?,?,?,?,?,?)`,
		agent.AgentID, link.ParentAgentID, agent.Project, link.Route, link.ParentRevision, link.CoveredSeq, link.SourceSeq); err != nil {
		return err
	}
	if err := BindInitialSideChatPosition(tx, agent.AgentID, running.SessionID, link.CoveredSeq); err != nil {
		return err
	}
	if err := writeRunning(tx, running); err != nil {
		return err
	}
	if err := writeStatus(tx, status); err != nil {
		return err
	}
	if kind != "annotation" {
		if _, err := tx.Exec(`INSERT INTO attachment_receipts
 (agent_id,request_id,payload_hash,message_json,action,delivery,updated_at)
 VALUES (?,?,?,?,'prompt','prepared',?)`, agent.AgentID, command, inputHash, input, formatTime(timeNow())); err != nil {
			return err
		}
	}
	return requireForkRow(tx.Exec(`UPDATE side_chat_creations SET published=1,phase='published',
 input_json=CASE WHEN input_kind='annotation' THEN input_json ELSE '' END,pid=0
 WHERE child_agent_id=? AND phase='allocating'`, agent.AgentID))
}
