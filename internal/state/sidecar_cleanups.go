package state

import (
	"database/sql"
	"errors"
	"time"
)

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
	_, err := s.db.Exec(`DELETE FROM sidecar_cleanups WHERE attempt = ?`, attempt)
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

const sidecarCleanupSelect = `SELECT attempt, consumer, owner_id, session, backend_type, backend_id, model_key, source_cwd, tries, last_error, last_tried_at, created_at FROM sidecar_cleanups`

func scanSidecarCleanups(rows *sql.Rows) ([]SidecarCleanup, error) {
	defer rows.Close()
	var out []SidecarCleanup
	for rows.Next() {
		var c SidecarCleanup
		var tried, created string
		if err := rows.Scan(&c.Attempt, &c.Consumer, &c.OwnerID, &c.Session, &c.BackendType, &c.BackendID, &c.ModelKey, &c.SourceCwd,
			&c.Tries, &c.LastError, &tried, &created); err != nil {
			return nil, err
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
