package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Follow-up revisit receipts (TS-16.R10/R11). One collection-scoped row owns a
// revisit command: its frozen bounded payload, its recipient and, for New
// agent, the identity reserved before the launch. Unsettled rows are how an
// operator recovers a command after a lost response or a reload.

// Revisit receipt states.
const (
	RevisitPrepared  = "prepared"  // accepted; no launch or delivery effect yet
	RevisitLaunching = "launching" // New agent identity reserved; launch may be in progress
	RevisitLaunched  = "launched"  // the reserved agent exists; delivery owed
	RevisitSending   = "sending"   // a source prompt is about to be or was attempted
	RevisitUncertain = "uncertain" // a source prompt may have landed; never replayed
	RevisitDelivered = "delivered"
	RevisitDiscarded = "discarded"
)

type FollowUpRevisit struct {
	CollectionID  string   `json:"collection_id"`
	RequestID     string   `json:"request_id"`
	PayloadHash   string   `json:"-"`
	ItemIDs       []string `json:"item_ids"`
	Instructions  string   `json:"instructions"`
	TargetKind    string   `json:"target_kind"`
	TargetAgentID string   `json:"target_agent_id,omitempty"`
	TargetName    string   `json:"target_name,omitempty"`
	LaunchJSON    string   `json:"-"`
	Body          string   `json:"body"`
	State         string   `json:"state"`
	Delivery      string   `json:"delivery,omitempty"`
	EffectID      string   `json:"effect_id,omitempty"`
	Error         string   `json:"error,omitempty"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
}

const revisitColumns = `collection_id, request_id, payload_hash, item_ids, instructions, target_kind, target_agent_id,
 target_name, launch_json, body, state, delivery, effect_id, error, created_at, updated_at`

func scanRevisit(row interface{ Scan(...any) error }) (FollowUpRevisit, error) {
	var r FollowUpRevisit
	var items string
	if err := row.Scan(&r.CollectionID, &r.RequestID, &r.PayloadHash, &items, &r.Instructions, &r.TargetKind,
		&r.TargetAgentID, &r.TargetName, &r.LaunchJSON, &r.Body, &r.State, &r.Delivery, &r.EffectID, &r.Error,
		&r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return r, ErrNotFound
		}
		return r, err
	}
	if err := json.Unmarshal([]byte(items), &r.ItemIDs); err != nil {
		return r, fmt.Errorf("state: revisit item ids: %w", err)
	}
	return r, nil
}

func (s *Store) FollowUpRevisit(collectionID, requestID string) (FollowUpRevisit, error) {
	return scanRevisit(s.db.QueryRow(`SELECT `+revisitColumns+` FROM follow_up_revisits
 WHERE collection_id = ? AND request_id = ?`, collectionID, requestID))
}

// ErrRevisitSelectionChanged is returned when a selected item is no longer
// at the revision the command was rendered from (TS-16.R11).
var ErrRevisitSelectionChanged = errors.New("state: revisit selection changed")

// AdmitFollowUpRevisit claims the selected items and persists the command in
// one transaction. An existing receipt is returned for replay or overlap.
// Otherwise every selected item must still be at its expected revision, so
// the frozen payload can never describe superseded content; a changed item
// returns ErrRevisitSelectionChanged with no receipt written.
func (s *Store) AdmitFollowUpRevisit(r FollowUpRevisit, expected map[string]int64) (FollowUpRevisit, error) {
	items, err := json.Marshal(r.ItemIDs)
	if err != nil {
		return r, err
	}
	if len(expected) != len(r.ItemIDs) {
		return r, fmt.Errorf("%w: every selected item needs an expected revision", ErrFollowUpInvalid)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	existing, err := scanRevisit(tx.QueryRow(`SELECT `+revisitColumns+` FROM follow_up_revisits
 WHERE collection_id = ? AND (request_id = ? OR
   (state NOT IN ('delivered','discarded') AND EXISTS (
     SELECT 1 FROM json_each(item_ids) AS selected JOIN json_each(?) AS incoming ON selected.value = incoming.value
   )))
 ORDER BY (request_id = ?) DESC, created_at, request_id LIMIT 1`,
		r.CollectionID, r.RequestID, string(items), r.RequestID))
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return r, err
	}
	for _, id := range r.ItemIDs {
		want, ok := expected[id]
		if !ok {
			return r, fmt.Errorf("%w: every selected item needs an expected revision", ErrFollowUpInvalid)
		}
		var revision int64
		err := tx.QueryRow(`SELECT revision FROM follow_ups WHERE item_id = ? AND collection_id = ?`, id, r.CollectionID).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) || err == nil && revision != want {
			return r, ErrRevisitSelectionChanged
		}
		if err != nil {
			return r, err
		}
	}
	now := formatTime(timeNow())
	if r.State == "" {
		r.State = RevisitPrepared
	}
	if r.TargetKind == "new" {
		// Allocate against the same snapshot that writes the reservation.
		r.TargetAgentID, err = newAgentID(tx)
		if err != nil {
			return r, err
		}
	}
	_, err = tx.Exec(`INSERT INTO follow_up_revisits (`+revisitColumns+`)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.CollectionID, r.RequestID, r.PayloadHash, string(items), r.Instructions, r.TargetKind, r.TargetAgentID,
		r.TargetName, r.LaunchJSON, r.Body, r.State, r.Delivery, r.EffectID, r.Error, now, now)
	if err != nil {
		return r, fmt.Errorf("state: create follow-up revisit: %w", err)
	}
	r.CreatedAt, r.UpdatedAt = now, now
	return r, tx.Commit()
}

// AdvanceFollowUpRevisit moves a receipt from one of the from states to state,
// recording delivery, effect and error. It reports whether the row moved, so
// a concurrent or settled receipt is never overwritten.
func (s *Store) AdvanceFollowUpRevisit(collectionID, requestID, state, delivery, effectID, errText string, from ...string) (bool, error) {
	if len(from) == 0 {
		return false, fmt.Errorf("state: revisit transition needs a from state")
	}
	args := []any{state, delivery, effectID, truncateBytes(errText, 2048), formatTime(timeNow()), collectionID, requestID}
	marks := ""
	for i, f := range from {
		if i > 0 {
			marks += ","
		}
		marks += "?"
		args = append(args, f)
	}
	res, err := s.db.Exec(`UPDATE follow_up_revisits SET state = ?, delivery = ?, effect_id = ?, error = ?, updated_at = ?
 WHERE collection_id = ? AND request_id = ? AND state IN (`+marks+`)`, args...)
	if err != nil {
		return false, fmt.Errorf("state: advance follow-up revisit: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// CommitFollowUpRevisitMail atomically inserts the recipient's mail and marks
// the receipt delivered, so a retry after a lost response finds the receipt
// settled and never inserts a second message (TS-16.R11).
func (s *Store) CommitFollowUpRevisitMail(collectionID, requestID string, mail Message) (FollowUpRevisit, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return FollowUpRevisit{}, fmt.Errorf("state: begin revisit mail: %w", err)
	}
	defer tx.Rollback()
	r, err := scanRevisit(tx.QueryRow(`SELECT `+revisitColumns+` FROM follow_up_revisits
 WHERE collection_id = ? AND request_id = ?`, collectionID, requestID))
	if err != nil {
		return r, err
	}
	if r.State == RevisitDelivered || r.State == RevisitDiscarded {
		return r, nil
	}
	if r.State != RevisitPrepared && r.State != RevisitLaunched {
		return r, fmt.Errorf("%w: revisit is %s", ErrFollowUpInvalid, r.State)
	}
	mail.Wake, mail.DeliveredVia = true, DeliveryPending
	effectID, err := insertMessageTx(tx, mail)
	if err != nil {
		return r, err
	}
	if err := EnsurePendingMailActivationTx(tx, mail.ToAgent); err != nil {
		return r, err
	}
	now := formatTime(timeNow())
	if _, err := tx.Exec(`UPDATE follow_up_revisits SET state = ?, delivery = 'mail', effect_id = ?, error = '', updated_at = ?
 WHERE collection_id = ? AND request_id = ?`, RevisitDelivered, effectID, now, collectionID, requestID); err != nil {
		return r, err
	}
	if err := tx.Commit(); err != nil {
		return r, err
	}
	r.State, r.Delivery, r.EffectID, r.Error, r.UpdatedAt = RevisitDelivered, "mail", effectID, "", now
	return r, nil
}

// UnsettledFollowUpRevisits lists a collection's commands that are neither
// delivered nor discarded, oldest first.
func (s *Store) UnsettledFollowUpRevisits(collectionID string) ([]FollowUpRevisit, error) {
	rows, err := s.db.Query(`SELECT `+revisitColumns+` FROM follow_up_revisits
 WHERE collection_id = ? AND state NOT IN ('delivered','discarded') ORDER BY created_at, request_id LIMIT 100`, collectionID)
	if err != nil {
		return nil, fmt.Errorf("state: list follow-up revisits: %w", err)
	}
	defer rows.Close()
	out := []FollowUpRevisit{}
	for rows.Next() {
		r, err := scanRevisit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FollowUpCollectionSummary is one retained collection as the operator
// discovers it (TS-16.R4).
type FollowUpCollectionSummary struct {
	FollowUpCollection
	OpenTotal int `json:"open_total"`
	ItemTotal int `json:"item_total"`
}

// FollowUpCollectionSummaries lists every retained collection with its item
// counts, by project slug and then age.
func (s *Store) FollowUpCollectionSummaries() ([]FollowUpCollectionSummary, error) {
	rows, err := s.db.Query(`SELECT c.collection_id, c.project_slug, c.token, c.title, c.created_at,
 COALESCE(SUM(CASE WHEN f.status = 'open' THEN 1 ELSE 0 END), 0), COUNT(f.item_id)
 FROM follow_up_collections c LEFT JOIN follow_ups f ON f.collection_id = c.collection_id
 GROUP BY c.collection_id ORDER BY c.project_slug, c.created_at, c.collection_id`)
	if err != nil {
		return nil, fmt.Errorf("state: list follow-up collections: %w", err)
	}
	defer rows.Close()
	out := []FollowUpCollectionSummary{}
	for rows.Next() {
		var c FollowUpCollectionSummary
		var created string
		if err := rows.Scan(&c.CollectionID, &c.ProjectSlug, &c.Token, &c.Title, &created, &c.OpenTotal, &c.ItemTotal); err != nil {
			return nil, err
		}
		c.CreatedAt, _ = parseTime(created)
		out = append(out, c)
	}
	return out, rows.Err()
}
