package state

import (
	"database/sql"
	"errors"
	"slices"
	"strconv"
)

var ErrSideChatMembership = errors.New("side chat membership changed or blocks this action")

func (s *Store) SideChatPromotion(child, command string, version int64) (SideChatLink, error) {
	return readSideChatPromotion(s.db, child, command, version)
}

func readSideChatPromotion(db rowQuerier, child, command string, version int64) (SideChatLink, error) {
	var link SideChatLink
	found, err := readSideChatCommand(db, child, command, "promote", strconv.FormatInt(version, 10), &link)
	if err != nil {
		return SideChatLink{}, err
	}
	if !found {
		return SideChatLink{}, ErrNotFound
	}
	return link, nil
}

func (s *Store) PromoteSideChat(child, parent, command string, version int64) (SideChatLink, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return SideChatLink{}, err
	}
	defer tx.Rollback()
	if prior, err := readSideChatPromotion(tx, child, command, version); !errors.Is(err, ErrNotFound) {
		return prior, err
	}
	link, err := scanSideChatLink(tx.QueryRow(`SELECT `+sideChatLinkColumns+` FROM side_chat_links WHERE child_agent_id=?`, child))
	if err != nil {
		return SideChatLink{}, err
	}
	if !link.Active || link.ParentAgentID != parent || link.LinkVersion != version {
		return SideChatLink{}, ErrSideChatConflict
	}
	var matched bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM agents c JOIN agents p ON p.agent_id=?
 WHERE c.agent_id=? AND c.project=? AND p.project=c.project AND p.grp=c.grp
 AND p.interface='chat' AND c.interface='chat')`, parent, child, link.Project).Scan(&matched)
	if err != nil {
		return SideChatLink{}, err
	}
	if !matched {
		return SideChatLink{}, ErrSideChatConflict
	}
	if _, err := tx.Exec(`UPDATE side_chat_links SET active=0, follow_enabled=0, link_version=link_version+1
 WHERE child_agent_id=?`, child); err != nil {
		return SideChatLink{}, err
	}
	link.Active, link.FollowEnabled, link.LinkVersion = false, false, version+1
	if err := writeSideChatCommand(tx, child, command, "promote", strconv.FormatInt(version, 10), link); err != nil {
		return SideChatLink{}, err
	}
	return link, tx.Commit()
}

func sideChatChildren(db interface {
	Query(string, ...any) (*sql.Rows, error)
}, parent string, activeAgentsOnly bool) ([]string, error) {
	rows, err := db.Query(`SELECT l.child_agent_id FROM side_chat_links l
JOIN agents a ON a.agent_id = l.child_agent_id
WHERE l.parent_agent_id = ? AND l.active = 1 AND (? = 0 OR a.archived = 0)
ORDER BY l.child_agent_id`, parent, activeAgentsOnly)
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

func (s *Store) SideChatChildIDs(parent string, activeAgentsOnly bool) ([]string, error) {
	return sideChatChildren(s.db, parent, activeAgentsOnly)
}

// SideChatParentID returns the current parent, or an empty ID for an independent agent.
func (s *Store) SideChatParentID(child string) (string, error) {
	return readSideChatParentID(s.db, child)
}

func readSideChatParentID(db rowQuerier, child string) (string, error) {
	var id string
	err := db.QueryRow(`SELECT parent_agent_id FROM side_chat_links WHERE child_agent_id = ? AND active = 1`, child).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// WriteAgentPlacement propagates an operator group move with its current links.
// The caller claims the agent and every child in the selected membership.
func (s *Store) WriteAgentPlacement(agent Agent, children []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	parent, err := readSideChatParentID(tx, agent.AgentID)
	if err != nil {
		return err
	}
	current, err := sideChatChildren(tx, agent.AgentID, false)
	if err != nil {
		return err
	}
	if parent != "" || !slices.Equal(current, children) {
		return ErrSideChatMembership
	}
	if err := writeAgent(tx, agent); err != nil {
		return err
	}
	if err := moveSideChatChildren(tx, agent.AgentID, agent.Group); err != nil {
		return err
	}
	return tx.Commit()
}

func moveSideChatChildren(tx *sql.Tx, parent, group string) error {
	_, err := tx.Exec(`UPDATE agents SET grp = ? WHERE agent_id IN
 (SELECT child_agent_id FROM side_chat_links WHERE parent_agent_id = ? AND active = 1)`, group, parent)
	return err
}

func checkSideChatArchive(tx *sql.Tx, id string, archived bool) error {
	var blocked bool
	if archived {
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM side_chat_links l
 JOIN agents a ON a.agent_id = l.child_agent_id
 WHERE l.parent_agent_id = ? AND l.active = 1 AND a.archived = 0)`, id).Scan(&blocked); err != nil {
			return err
		}
	} else if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM side_chat_links l
 JOIN agents a ON a.agent_id = l.parent_agent_id
 WHERE l.child_agent_id = ? AND l.active = 1 AND a.archived = 1)`, id).Scan(&blocked); err != nil {
		return err
	}
	if blocked {
		return ErrSideChatMembership
	}
	return nil
}
