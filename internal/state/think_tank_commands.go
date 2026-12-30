package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var ErrThinkTankMemberIntervention = errors.New("room members must use the room turn protocol")
var ErrThinkTankControlRevision = errors.New("room revision changed")

// ThinkTankStaleLimitError identifies a changed allowance while retaining
// the desktop's existing conflict status.
type ThinkTankStaleLimitError struct {
	Current int
}

func (e *ThinkTankStaleLimitError) Error() string {
	return thinkTankConflict("the turn limit is now %d", e.Current).Error()
}

func (*ThinkTankStaleLimitError) Unwrap() error { return ErrThinkTankConflict }

// ThinkTankAgentCommand binds normalized caller intent before resolving
// mutable launch settings, mentions, anchors or recipients.
type ThinkTankAgentCommand struct {
	RoomID    string
	Actor     ThinkTankActor
	RequestID string
	Operation string
	Intent    []byte
}

type ThinkTankControl struct {
	Action    string
	Revision  int64
	Target    string
	AttemptID string
	Judge     string
	AgentID   string
	Expected  int
	Limit     int
	Confirm   string
}

// ReplayAgentThinkTankControl precedes mutable judge preset resolution.
func (s *Store) ReplayAgentThinkTankControl(c ThinkTankAgentCommand) (ThinkTankDetail, int64, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return ThinkTankDetail{}, 0, false, err
	}
	defer tx.Rollback()
	return replayThinkTankControl(tx, c)
}

func replayThinkTankControl(tx *sql.Tx, c ThinkTankAgentCommand) (ThinkTankDetail, int64, bool, error) {
	result, found, err := readThinkTankCommand(tx, c)
	if !found || err != nil {
		return ThinkTankDetail{}, 0, false, err
	}
	revision, err := strconv.ParseInt(result, 10, 64)
	if err != nil {
		return ThinkTankDetail{}, 0, false, err
	}
	d, err := readThinkTankDetail(tx, c.RoomID)
	return d, revision, true, err
}

func (s *Store) CommitAgentThinkTankControl(c ThinkTankAgentCommand, action ThinkTankControl) (ThinkTankDetail, int64, error) {
	roomID := c.RoomID
	var revision int64
	out, err := s.thinkTankTx(roomID, func(tx *sql.Tx, d ThinkTankDetail) error {
		saved, replay, err := readThinkTankCommand(tx, c)
		if err != nil {
			return err
		}
		if replay {
			revision, err = strconv.ParseInt(saved, 10, 64)
			if err != nil {
				return err
			}
			return errNoThinkTankChange
		}
		if err := requireThinkTankControlRevision(d, action.Revision); err != nil {
			return err
		}
		if err := requirePipelineRoomOpen(tx, roomID); err != nil {
			return err
		}
		switch action.Action {
		case "pause":
			err = pauseThinkTankTx(tx, d, roomID)
		case "resume":
			err = resumeThinkTankTx(tx, d, roomID)
		case "end":
			err = requestThinkTankEndTx(tx, d, c.Actor)
		case "retry":
			switch action.Target {
			case "setup":
				err = retryThinkTankSetupTx(tx, d, roomID)
			case "turn":
				err = retryThinkTankOpeningTx(tx, d, roomID, action.AttemptID, "")
			case "judge":
				err = retryThinkTankJudgeTx(tx, d, roomID, action.Judge)
			default:
				return thinkTankInvalid("retry requires setup, turn or judge")
			}
		case "increase":
			if action.AgentID == c.Actor.ID {
				return thinkTankConflict("an agent cannot increase its own allowance")
			}
			if action.Limit <= action.Expected || action.Limit < 1 || action.Limit > ThinkTankMaxTurnLimit {
				return thinkTankInvalid("the new turn limit must be higher and at most %d", ThinkTankMaxTurnLimit)
			}
			id, idErr := newThinkTankID("limit_", 16)
			if idErr != nil {
				return idErr
			}
			err = increaseThinkTankLimitTx(tx, d, ThinkTankLimitChange{
				RoomID: roomID, AgentID: action.AgentID, CommandID: id, Expected: action.Expected, Limit: action.Limit,
			})
		default:
			return thinkTankInvalid("unknown room control")
		}
		if err != nil && !errors.Is(err, errNoThinkTankChange) {
			return err
		}
		revision = d.Room.Revision + 1
		return insertThinkTankCommand(tx, c, strconv.FormatInt(revision, 10))
	})
	return out, revision, err
}

func requireThinkTankControlRevision(d ThinkTankDetail, revision int64) error {
	if d.Room.Revision != revision {
		return fmt.Errorf("%w: the room revision is now %d", ErrThinkTankControlRevision, d.Room.Revision)
	}
	return nil
}

func recordHumanThinkTankControl(tx *sql.Tx, d ThinkTankDetail, action string, apply func() error) error {
	if err := apply(); err != nil {
		return err
	}
	key, err := newThinkTankID("human_", 16)
	if err != nil {
		return err
	}
	actor, _ := json.Marshal(HumanThinkTankActor())
	_, err = tx.Exec(`INSERT INTO think_tank_room_commands(room_id, command_key, intent, operation, actor, result, created_at)
VALUES(?, ?, '', ?, ?, ?, ?)`, d.Room.RoomID, key, "control:"+action, string(actor),
		strconv.FormatInt(d.Room.Revision+1, 10), formatTime(timeNow()))
	return err
}

type ThinkTankControlRecord struct {
	Action    string         `json:"action"`
	Actor     ThinkTankActor `json:"actor"`
	Revision  int64          `json:"revision"`
	CreatedAt time.Time      `json:"created_at"`
}

func readThinkTankControls(q thinkTankQueryer, roomID string, limit int) ([]ThinkTankControlRecord, error) {
	rows, err := q.Query(`SELECT operation, actor, result, created_at FROM think_tank_room_commands
WHERE room_id = ? AND operation LIKE 'control:%' ORDER BY rowid DESC LIMIT ?`, roomID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ThinkTankControlRecord
	for rows.Next() {
		var record ThinkTankControlRecord
		var actor, created string
		if err := rows.Scan(&record.Action, &actor, &record.Revision, &created); err != nil {
			return nil, err
		}
		record.Action = record.Action[len("control:"):]
		if err := json.Unmarshal([]byte(actor), &record.Actor); err != nil {
			return nil, err
		}
		record.CreatedAt, err = parseTime(created)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, rows.Err()
}

func (c ThinkTankAgentCommand) identity() (string, string, error) {
	actor, err := standaloneThinkTankActor(c.Actor)
	if err != nil {
		return "", "", err
	}
	if actor.Kind != ThinkTankActorAgent || c.RoomID == "" || len(c.Intent) == 0 {
		return "", "", thinkTankInvalid("agent, room and command intent are required")
	}
	operation, _, _ := strings.Cut(c.Operation, ":")
	key, err := thinkTankAgentCommandKey(actor, operation, c.RequestID)
	return key, thinkTankDigest(c.Intent), err
}

func readThinkTankCommand(q thinkTankQueryer, c ThinkTankAgentCommand) (string, bool, error) {
	key, intent, err := c.identity()
	if err != nil {
		return "", false, err
	}
	var savedIntent, result string
	err = q.QueryRow(`SELECT intent, result FROM think_tank_room_commands WHERE room_id = ? AND command_key = ?`,
		c.RoomID, key).Scan(&savedIntent, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, requireThinkTankCommandKeyFree(q, c.RoomID, key)
	}
	if err != nil {
		return "", false, fmt.Errorf("state: read room command: %w", err)
	}
	if savedIntent != intent {
		return "", false, thinkTankConflict("request id reused with different room command intent")
	}
	return result, true, nil
}

// requireThinkTankCommandKeyFree refuses a caller's request ID that another
// retained room already owns, through either its receipt or its annotation
// launch claim. A room holding its own launch claim keeps its replay. Writers
// reach this in the transaction that commits their effect (TS-14.R36/R39).
func requireThinkTankCommandKeyFree(q thinkTankQueryer, roomID, key string) error {
	var taken bool
	if err := q.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM think_tank_annotation_launches WHERE room_id = ?1 AND command_key = ?2)
AND (EXISTS(SELECT 1 FROM think_tank_room_commands WHERE command_key = ?2 AND room_id <> ?1)
  OR EXISTS(SELECT 1 FROM think_tank_annotation_launches WHERE command_key = ?2 AND room_id <> ?1))`,
		roomID, key).Scan(&taken); err != nil {
		return fmt.Errorf("state: read room command owner: %w", err)
	}
	if taken {
		return thinkTankConflict("request id already used in another room")
	}
	return nil
}

func insertThinkTankCommand(tx *sql.Tx, c ThinkTankAgentCommand, result string) error {
	key, intent, err := c.identity()
	if err != nil {
		return err
	}
	actor, _ := json.Marshal(c.Actor)
	_, err = tx.Exec(`INSERT INTO think_tank_room_commands(room_id, command_key, intent, operation, actor, result, created_at)
VALUES(?, ?, ?, ?, ?, ?, ?)`, c.RoomID, key, intent, c.Operation, string(actor), result, formatTime(timeNow()))
	return err
}

// The roster is read in the write transaction and retains departed members
// and earlier judges when a failed judge is replaced.
func checkThinkTankIntervention(d ThinkTankDetail, actor ThinkTankActor, private bool) error {
	member := d.Room.JudgeAgentID == actor.ID
	for _, row := range d.Members {
		member = member || row.AgentID == actor.ID
	}
	if member && !(private && d.Room.Phase == ThinkTankPhaseEnded && d.Active == nil &&
		(d.Room.JudgeConfig == "" || d.Room.JudgeStatus == ThinkTankJudgeCompleted)) {
		return ErrThinkTankMemberIntervention
	}
	return nil
}
