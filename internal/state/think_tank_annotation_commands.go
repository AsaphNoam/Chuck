package state

import (
	"database/sql"
	"errors"
	"fmt"
)

type ThinkTankAnnotationLaunch struct {
	AgentID    string `json:"agent_id"`
	Generation string `json:"-"`
	State      string `json:"state"`
	Active     bool   `json:"active"`
}

func readThinkTankAnnotationLaunch(q thinkTankQueryer, c ThinkTankAgentCommand) (ThinkTankAnnotationLaunch, error) {
	key, intent, err := c.identity()
	if err != nil {
		return ThinkTankAnnotationLaunch{}, err
	}
	var launch ThinkTankAnnotationLaunch
	var savedIntent string
	err = q.QueryRow(`SELECT intent, agent_id, generation, state, active FROM think_tank_annotation_launches
WHERE room_id = ? AND command_key = ?`, c.RoomID, key).Scan(&savedIntent, &launch.AgentID,
		&launch.Generation, &launch.State, &launch.Active)
	if errors.Is(err, sql.ErrNoRows) {
		return ThinkTankAnnotationLaunch{}, nil
	}
	if err != nil {
		return ThinkTankAnnotationLaunch{}, err
	}
	if savedIntent != intent {
		return ThinkTankAnnotationLaunch{}, thinkTankConflict("request id reused with different annotation intent")
	}
	return launch, nil
}

// InspectAgentThinkTankAnnotation orders replay and membership checks before
// the server resolves anchors or prepares a recipient launch.
func (s *Store) InspectAgentThinkTankAnnotation(c ThinkTankAgentCommand, private bool) (ThinkTankDetail, ThinkTankInput, ThinkTankAnnotationLaunch, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return ThinkTankDetail{}, ThinkTankInput{}, ThinkTankAnnotationLaunch{}, err
	}
	defer tx.Rollback()
	d, err := readThinkTankDetail(tx, c.RoomID)
	if err != nil {
		return d, ThinkTankInput{}, ThinkTankAnnotationLaunch{}, err
	}
	id, found, err := readThinkTankCommand(tx, c)
	if err != nil {
		return d, ThinkTankInput{}, ThinkTankAnnotationLaunch{}, err
	}
	if found {
		input, err := scanThinkTankInput(tx.QueryRow(`SELECT `+thinkTankInputColumns+` FROM think_tank_inputs WHERE input_id = ?`, id))
		launch, launchErr := readThinkTankAnnotationLaunch(tx, c)
		return d, input, launch, errors.Join(err, launchErr)
	}
	launch, err := readThinkTankAnnotationLaunch(tx, c)
	if err != nil {
		return d, ThinkTankInput{}, launch, err
	}
	return d, ThinkTankInput{}, launch, checkThinkTankIntervention(d, c.Actor, private)
}

// ClaimThinkTankAnnotationLaunch chooses exactly one launch owner, or a retry
// owner for undelivered mail to the originally confirmed recipient.
func (s *Store) ClaimThinkTankAnnotationLaunch(c ThinkTankAgentCommand, generation string) (ThinkTankAnnotationLaunch, bool, error) {
	key, intent, err := c.identity()
	if err != nil {
		return ThinkTankAnnotationLaunch{}, false, err
	}
	var launch ThinkTankAnnotationLaunch
	owned := false
	_, err = s.thinkTankTx(c.RoomID, func(tx *sql.Tx, d ThinkTankDetail) error {
		// A direct delivery may have committed after the caller inspected
		// this request. The input receipt and launch share one namespace.
		_, delivered, err := readThinkTankCommand(tx, c)
		if err != nil {
			return err
		}
		launch, err = readThinkTankAnnotationLaunch(tx, c)
		if err != nil {
			return err
		}
		if delivered {
			return errNoThinkTankChange
		}
		if err := checkThinkTankIntervention(d, c.Actor, true); err != nil {
			return err
		}
		if launch.AgentID != "" {
			if launch.Active || launch.State != "confirmed" {
				return errNoThinkTankChange
			}
			_, err = tx.Exec(`UPDATE think_tank_annotation_launches SET active = 1 WHERE room_id = ? AND command_key = ?`, c.RoomID, key)
			owned, launch.Active = true, true
			return err
		}
		if generation == "" {
			return thinkTankInvalid("annotation launch needs a reserved generation")
		}
		id, err := newAgentID(tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO think_tank_annotation_launches(room_id, command_key, intent, agent_id, generation, state, active)
VALUES(?, ?, ?, ?, ?, 'launching', 1)`, c.RoomID, key, intent, id, generation)
		launch = ThinkTankAnnotationLaunch{AgentID: id, Generation: generation, State: "launching", Active: true}
		owned = true
		return err
	})
	return launch, owned, err
}

// ResolveThinkTankAnnotationLaunch closes the launch boundary. Confirmation
// is written in the runtime's SQLite publication transaction, so an error
// or lost response after that commit still returns the exact target.
func (s *Store) ResolveThinkTankAnnotationLaunch(c ThinkTankAgentCommand, generation string, failed bool) (ThinkTankAnnotationLaunch, error) {
	key, _, err := c.identity()
	if err != nil {
		return ThinkTankAnnotationLaunch{}, err
	}
	state := "uncertain"
	if failed {
		state = "failed"
	}
	err = s.updateThinkTankAnnotationLaunch(c.RoomID, `UPDATE think_tank_annotation_launches SET state = ?
WHERE room_id = ? AND command_key = ? AND generation = ? AND state = 'launching'`, state, c.RoomID, key, generation)
	if err != nil {
		return ThinkTankAnnotationLaunch{}, err
	}
	return readThinkTankAnnotationLaunch(s.db, c)
}

func (s *Store) ReleaseThinkTankAnnotationLaunch(c ThinkTankAgentCommand, generation string) error {
	key, _, err := c.identity()
	if err != nil {
		return err
	}
	return s.updateThinkTankAnnotationLaunch(c.RoomID, `UPDATE think_tank_annotation_launches
SET active = 0, state = CASE WHEN state = 'launching' THEN 'uncertain' ELSE state END
WHERE room_id = ? AND command_key = ? AND generation = ? AND active = 1`, c.RoomID, key, generation)
}

func (s *Store) updateThinkTankAnnotationLaunch(roomID, query string, args ...any) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(query, args...)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return err
	} else if changed == 0 {
		return nil
	}
	if err := bumpThinkTankTx(tx, roomID); err != nil {
		return err
	}
	return tx.Commit()
}

func recoverThinkTankAnnotationLaunches(tx *sql.Tx) error {
	if _, err := tx.Exec(`UPDATE think_tanks SET revision = revision + 1, updated_at = ?
WHERE room_id IN (SELECT room_id FROM think_tank_annotation_launches WHERE active = 1)`, formatTime(timeNow())); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE think_tank_annotation_launches
SET active = 0, state = CASE WHEN state = 'launching' THEN 'uncertain' ELSE state END WHERE active = 1`)
	return err
}

func readThinkTankAnnotationLaunches(q thinkTankQueryer, roomID string) ([]ThinkTankAnnotationLaunch, bool, error) {
	var active bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM think_tank_annotation_launches WHERE room_id = ? AND active = 1)`,
		roomID).Scan(&active); err != nil {
		return nil, false, err
	}
	rows, err := q.Query(`SELECT agent_id, state, active FROM think_tank_annotation_launches
WHERE room_id = ? AND state <> 'delivered' ORDER BY active DESC, rowid DESC LIMIT 10`, roomID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []ThinkTankAnnotationLaunch
	for rows.Next() {
		var launch ThinkTankAnnotationLaunch
		if err := rows.Scan(&launch.AgentID, &launch.State, &launch.Active); err != nil {
			return nil, false, err
		}
		out = append(out, launch)
	}
	return out, active, rows.Err()
}

func (s *Store) CommitAgentThinkTankAnnotation(c ThinkTankAgentCommand, body, context string, mail *Message, fresh bool) (ThinkTankInput, ThinkTankDetail, error) {
	return s.addThinkTankInput(c.RoomID, "", ThinkTankEntryAnnotation, body, context, nil, mail != nil, func(tx *sql.Tx) error {
		if fresh {
			launch, err := readThinkTankAnnotationLaunch(tx, c)
			if err != nil {
				return err
			}
			if launch.AgentID != mail.ToAgent || !launch.Active || launch.State != "confirmed" {
				return thinkTankConflict("the annotation recipient launch has not been confirmed")
			}
			if _, err := tx.Exec(`UPDATE think_tank_annotation_launches SET active = 0, state = 'delivered'
WHERE room_id = ? AND agent_id = ?`, c.RoomID, mail.ToAgent); err != nil {
				return err
			}
		}
		var eligible bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM agents a JOIN running r ON r.agent_id = a.agent_id
WHERE a.agent_id = ? AND a.archived = 0 AND a.interface = 'chat')`, mail.ToAgent).Scan(&eligible); err != nil {
			return fmt.Errorf("state: read annotation recipient: %w", err)
		}
		if !eligible {
			return thinkTankConflict("the original annotation recipient must be a running chat")
		}
		return writeThinkTankAnnotationMailTx(tx, *mail, body)
	}, &c)
}
