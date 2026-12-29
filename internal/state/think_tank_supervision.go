package state

import (
	"database/sql"
	"errors"
)

type ThinkTankListedRoom struct {
	Position int64
	Room     ThinkTank
}

func (s *Store) ReadThinkTankRecord(roomID string) (ThinkTank, error) {
	return scanThinkTank(s.db.QueryRow(`SELECT `+thinkTankColumns+` FROM think_tanks WHERE room_id = ?`, roomID))
}

func (s *Store) ThinkTankRoomListHead() (int64, error) {
	var head int64
	err := s.db.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM think_tank_discovery`).Scan(&head)
	return head, err
}

func (s *Store) ListThinkTankSupervisionRooms(project string, after, head int64, limit int) ([]ThinkTankListedRoom, error) {
	// The separate row position keeps the room's storage key out of the
	// transport and orders all continuations below the first read's head.
	rows, err := s.db.Query(`SELECT d.seq, r.room_id, r.title, r.origin_project, r.phase, r.control, r.revision, r.judge_status,
  r.actor_kind, r.actor_id, r.actor_name FROM think_tank_discovery d JOIN think_tanks r ON r.room_id = d.room_id
WHERE d.seq > ? AND d.seq <= ? AND (? = '' OR r.origin_project = ?) ORDER BY d.seq LIMIT ?`, after, head, project, project, limit)
	if err != nil {
		return nil, err
	}
	out := []ThinkTankListedRoom{}
	for rows.Next() {
		var row ThinkTankListedRoom
		r := &row.Room
		if err := rows.Scan(&row.Position, &r.RoomID, &r.Title, &r.OriginProject, &r.Phase, &r.Control, &r.Revision,
			&r.JudgeStatus, &r.Actor.Kind, &r.Actor.ID, &r.Actor.Name); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, row)
	}
	if err := closeRows(rows, "room supervision list"); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) ThinkTankPublishedEntryHead(roomID string) (int64, error) {
	var head int64
	err := s.db.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM think_tank_entries WHERE room_id = ?`, roomID).Scan(&head)
	return head, err
}

func (s *Store) ThinkTankPublicActivityHead(roomID string) (int64, error) {
	var head int64
	err := s.db.QueryRow(`SELECT COALESCE(MAX(v.seq),0) FROM think_tank_activity v
JOIN think_tank_attempts a ON a.attempt_id = v.attempt_id
WHERE v.room_id = ? AND NOT (a.turn = 'opening' AND a.state != 'finalized')`, roomID).Scan(&head)
	return head, err
}

func (s *Store) PublishedThinkTankSynthesis(roomID string) (ThinkTankEntry, error) {
	e, err := scanThinkTankEntry(s.db.QueryRow(`SELECT `+thinkTankEntryColumns+` FROM think_tank_entries
WHERE room_id = ? AND kind = ? ORDER BY seq DESC LIMIT 1`, roomID, ThinkTankEntrySynthesis))
	if errors.Is(err, sql.ErrNoRows) {
		return ThinkTankEntry{}, ErrNotFound
	}
	return e, err
}
