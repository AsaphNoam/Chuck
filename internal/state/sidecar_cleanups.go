package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"time"
)

var ErrFollowUpCleanupOwed = errors.New("the earlier formulation still needs Antigravity cleanup")

// SidecarCleanup is one owed disposal of a sidecar's temporary provider
// session (TS-15.R8). It names the backend configuration that created the
// session, never the originating agent's current selection, and it carries no
// secrets: the disposal rebuilds that backend's environment from config.
type SidecarCleanup struct {
	Attempt     string
	Consumer    string
	OwnerID     string // the consumer's record, e.g. a follow-up item
	Session     string
	BackendType string
	BackendID   string
	ModelKey    string
	SourceCwd   string
	Tries       int
	LastError   string
	LastTriedAt time.Time
	CreatedAt   time.Time
	// Allocation changes the row's session key to a unique allocation ID.
	// Its separately recorded Child is private, verified provider evidence.
	Allocation     *SidecarAllocation
	allocationJSON string
}

// SidecarAllocation is the creating scope and local ownership evidence for
// an R133 provider effect. Binding is an opaque identity, with no credentials.
type SidecarAllocation struct {
	Route, Binding, Source, ModelID, Scratch, Child string
	Effort                                          string
	Fast                                            bool
	PID                                             int
	Birth                                           ProcessProof
	// Older rows lack this flag and may already owe provider disposal.
	BeforeAllocation bool                 `json:",omitempty"`
	Recovery         *SidecarLocalProcess `json:",omitempty"`
}

type SidecarLocalProcess struct {
	Scratch string
	PID     int
	Birth   ProcessProof
}

// ReserveFollowUpSidecar commits the exact allocation before local startup.
// A superseded attempt or any earlier owed disposal blocks the reservation.
func (s *Store) ReserveFollowUpSidecar(c SidecarCleanup) error {
	if c.Allocation == nil || c.Allocation.Child != "" {
		return ErrFollowUpInvalid
	}
	raw, err := json.Marshal(c.Allocation)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`INSERT INTO sidecar_cleanups
 (attempt, consumer, owner_id, session, backend_type, backend_id, model_key, source_cwd, created_at, allocation_json)
 SELECT ?, 'follow-up', item_id, ?, ?, ?, ?, ?, ?, ?
 FROM follow_ups WHERE item_id = ? AND gen_attempt = ? AND gen_state = 'running' AND status = 'open'
 AND revision = gen_expected_revision AND NOT EXISTS (
 SELECT 1 FROM sidecar_cleanups WHERE consumer = 'follow-up' AND owner_id = follow_ups.item_id)`,
		c.Attempt, c.Session, c.BackendType, c.BackendID, c.ModelKey, c.SourceCwd, formatTime(timeNow()), string(raw), c.OwnerID, c.Attempt)
	return requireSidecarRow(res, err)
}

// RecordSidecarAllocationChild updates only the original still-owed allocation.
// An item mutation can revoke delivery without releasing cleanup ownership.
func (s *Store) RecordSidecarAllocationChild(c SidecarCleanup, child string) error {
	if c.Allocation == nil || child == "" || child == c.Allocation.Source || len(child) > MaxCursorBytes {
		return ErrFollowUpInvalid
	}
	if !s.NativeSessionUnused(child) {
		return ErrFollowUpConflict
	}
	if c.Allocation.Child != "" && c.Allocation.Child != child {
		return ErrFollowUpConflict
	}
	after := *c.Allocation
	after.Child = child
	return s.UpdateSidecarAllocation(c, after)
}

// allocationEvidence retains the exact comparison bytes read on restart.
// Older process births were timestamps, including nested recovery births.
// Once the caller advances its snapshot, compare the new encoding instead.
func (c SidecarCleanup) allocationEvidence() ([]byte, error) {
	if c.allocationJSON != "" {
		var original *SidecarAllocation
		if err := json.Unmarshal([]byte(c.allocationJSON), &original); err != nil {
			return nil, err
		}
		if reflect.DeepEqual(original, c.Allocation) {
			return []byte(c.allocationJSON), nil
		}
	}
	return json.Marshal(c.Allocation)
}

// UpdateSidecarAllocation advances ownership without replacing newer evidence.
func (s *Store) UpdateSidecarAllocation(c SidecarCleanup, after SidecarAllocation) error {
	before, err := c.allocationEvidence()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(after)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE sidecar_cleanups SET allocation_json = ?
 WHERE attempt = ? AND session = ? AND allocation_json = ?`, string(raw), c.Attempt, c.Session, string(before))
	return requireSidecarRow(res, err)
}

func requireSidecarRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrFollowUpConflict
	}
	return nil
}

// VerifySidecarAllocation checks the owed private child before prompt admission.
func (s *Store) VerifySidecarAllocation(c SidecarCleanup) error {
	raw, err := c.allocationEvidence()
	if err != nil {
		return err
	}
	var exists bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sidecar_cleanups
 WHERE attempt = ? AND session = ? AND allocation_json = ?)`, c.Attempt, c.Session, string(raw)).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrFollowUpConflict
	}
	return nil
}

// RecordSidecarCleanup retains c before anything else learns of its session.
// Recording the same attempt and session again is a no-op.
func (s *Store) RecordSidecarCleanup(c SidecarCleanup) error {
	_, err := s.db.Exec(`INSERT INTO sidecar_cleanups (attempt, consumer, owner_id, session, backend_type, backend_id, model_key, source_cwd, created_at)
 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(attempt, session) DO NOTHING`,
		c.Attempt, c.Consumer, c.OwnerID, c.Session, c.BackendType, c.BackendID, c.ModelKey, c.SourceCwd, formatTime(timeNow()))
	return err
}

// PendingSidecarCleanups lists every owed disposal, oldest first.
func (s *Store) PendingSidecarCleanups() ([]SidecarCleanup, error) {
	rows, err := s.db.Query(sidecarCleanupSelect + ` ORDER BY created_at, attempt`)
	if err != nil {
		return nil, err
	}
	return scanSidecarCleanups(rows)
}

// SidecarCleanupKey is a keyset position in primary-key order.
type SidecarCleanupKey struct{ Attempt, Session string }

// SidecarCleanupsAfter reads at most limit owed disposals after the cursor in
// primary-key order, so a reconciliation sweep's discovery is bounded however
// large the backlog grows (ARCH-POST028-13, TS-15.R8, INV §16).
func (s *Store) SidecarCleanupsAfter(after SidecarCleanupKey, limit int) ([]SidecarCleanup, error) {
	rows, err := s.db.Query(sidecarCleanupSelect+` WHERE (attempt, session) > (?, ?) ORDER BY attempt, session LIMIT ?`, after.Attempt, after.Session, limit)
	if err != nil {
		return nil, err
	}
	return scanSidecarCleanups(rows)
}

// FollowUpCleanupsOwed counts owed formulation disposals in a collection.
func (s *Store) FollowUpCleanupsOwed(collectionID string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM sidecar_cleanups c JOIN follow_ups f ON f.item_id = c.owner_id
 WHERE c.consumer = 'follow-up' AND f.collection_id = ?`, collectionID).Scan(&n)
	return n, err
}

// ResolveSidecarAttempt removes every session of attempt once the attempt
// confirmed all of them disposed.
func (s *Store) ResolveSidecarAttempt(attempt string) error {
	_, err := s.db.Exec(`DELETE FROM sidecar_cleanups WHERE attempt = ? AND allocation_json = ''`, attempt)
	return err
}

// ResolveSidecarCleanup removes one session once its disposal is confirmed.
func (s *Store) ResolveSidecarCleanup(attempt, session string) error {
	_, err := s.db.Exec(`DELETE FROM sidecar_cleanups WHERE attempt = ? AND session = ?`, attempt, session)
	return err
}

// FailSidecarCleanup records a failed disposal; the row stays owed.
func (s *Store) FailSidecarCleanup(attempt, session, reason string) error {
	_, err := s.db.Exec(`UPDATE sidecar_cleanups SET tries = tries + 1, last_error = ?, last_tried_at = ? WHERE attempt = ? AND session = ?`,
		truncateBytes(reason, 500), formatTime(timeNow()), attempt, session)
	return err
}

const sidecarCleanupSelect = `SELECT attempt, consumer, owner_id, session, backend_type, backend_id, model_key, source_cwd, tries, last_error, last_tried_at, created_at, allocation_json FROM sidecar_cleanups`

func scanSidecarCleanups(rows *sql.Rows) ([]SidecarCleanup, error) {
	defer rows.Close()
	var out []SidecarCleanup
	for rows.Next() {
		var c SidecarCleanup
		var tried, created, allocation string
		if err := rows.Scan(&c.Attempt, &c.Consumer, &c.OwnerID, &c.Session, &c.BackendType, &c.BackendID, &c.ModelKey, &c.SourceCwd,
			&c.Tries, &c.LastError, &tried, &created, &allocation); err != nil {
			return nil, err
		}
		if allocation != "" {
			c.allocationJSON = allocation
			if err := json.Unmarshal([]byte(allocation), &c.Allocation); err != nil {
				return nil, err
			}
		}
		if tried != "" {
			c.LastTriedAt, _ = parseTime(tried)
		}
		c.CreatedAt, _ = parseTime(created)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return out, nil
}
