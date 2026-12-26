package state

import (
	"context"
	"database/sql"
	"errors"
)

// HasHistorySession checks the recorded identity on the read-only history connection.
func (s *Store) HasHistorySession(ctx context.Context, agentID string) (bool, error) {
	var found int
	err := s.history.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE agent_id = ?`, agentID).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// ReadSearchMatchDocument reports the document's byte length and returns its text
// only when it can contain the requested range and fits the read budget. The
// size check and content selection see the same row version.
func (s *Store) ReadSearchMatchDocument(ctx context.Context, agentID, documentID string, end, maxBytes int) (size int, content string, err error) {
	err = s.history.QueryRowContext(ctx, `
SELECT length(CAST(content AS BLOB)),
       CASE WHEN length(CAST(content AS BLOB)) BETWEEN ? AND ? THEN content ELSE '' END
FROM sessions_fts WHERE agent_id = ? AND document_id = ?`, end, maxBytes, agentID, documentID).Scan(&size, &content)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return size, content, err
}

// ReadSearchMatchProvenance returns compatible JSON within the byte budget.
// Incompatible metadata produces compatible=false; an absent row allows the
// caller to try reconstruction from retained history.
func (s *Store) ReadSearchMatchProvenance(ctx context.Context, agentID, documentID, digest string, maxBytes int) (raw string, compatible bool, err error) {
	// Scan the version as an integer so corrupt metadata stays a read error.
	var version int
	var spans sql.NullString
	err = s.history.QueryRowContext(ctx, `
SELECT version,
       CASE WHEN version = 1 AND content_sha256 = ? AND length(CAST(spans_json AS BLOB)) <= ?
            THEN spans_json END
FROM session_search_spans WHERE agent_id = ? AND document_id = ?`, digest, maxBytes, agentID, documentID).Scan(&version, &spans)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return spans.String, spans.Valid, err
}
