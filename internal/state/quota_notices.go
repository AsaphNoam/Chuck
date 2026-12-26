package state

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
)

func QuotaNoticeKey(q QuotaIntent) string {
	sum := sha256.Sum256([]byte(q.AgentID + "\x00" + q.EpisodeID + "\x00" + q.AttemptToken))
	return "quota-notice-" + hex.EncodeToString(sum[:])
}

// retireQuotaNoticeTx transfers only the outstanding transcript obligation.
// A replaced attempt has no authority over owner state or chain settlement.
func retireQuotaNoticeTx(tx *sql.Tx, q QuotaIntent) error {
	if !q.ProviderStarted || q.NoticeConfirmed || (q.NoticeKey == "" && !q.SuccessConfirmed) {
		return nil
	}
	key := q.NoticeKey
	if key == "" {
		key = QuotaNoticeKey(q)
	}
	_, err := tx.Exec(`INSERT INTO quota_retired_notices
(agent_id, episode_id, attempt_token, continued_generation, continued_turn, notice_key)
VALUES (?, ?, ?, ?, ?, ?)`, q.AgentID, q.EpisodeID, q.AttemptToken, q.ContinuedGeneration, q.ContinuedTurn, key)
	return err
}

type QuotaNoticeCursor struct {
	AgentID, EpisodeID, AttemptToken string
}

// QuotaNoticeWork carries the exact identity needed to re-read a current
// attempt or append a retired notice. It carries no current episode revision.
type QuotaNoticeWork struct {
	QuotaNoticeCursor
	Generation, Turn, Key string
	Retired               bool
}

// PendingQuotaNotices scans a bounded page of current and retired attempts.
// Older databases may have success evidence without a key, including rows
// held as uncertain by the previous startup recovery.
func (s *Store) PendingQuotaNotices(after QuotaNoticeCursor, limit int) ([]QuotaNoticeWork, error) {
	if limit < 1 || limit > MaxQuotaDueBatch {
		return nil, ErrQuotaConflict
	}
	rows, err := s.db.Query(`
SELECT agent_id, episode_id, attempt_token, continued_generation, continued_turn, notice_key, 0 AS retired
FROM quota_intents
WHERE provider_started=1 AND (
  ((notice_key<>'' OR success_confirmed=1) AND (notice_confirmed=0 OR state='claimed')) OR
  (success_confirmed=1 AND state='needs_attention' AND reason_code='uncertain_delivery')
)
AND agent_id>=? AND (agent_id, episode_id, attempt_token) > (?, ?, ?)
UNION ALL
SELECT agent_id, episode_id, attempt_token, continued_generation, continued_turn, notice_key, 1
FROM quota_retired_notices
WHERE (agent_id, episode_id, attempt_token) > (?, ?, ?)
ORDER BY agent_id, episode_id, attempt_token LIMIT ?`,
		after.AgentID, after.AgentID, after.EpisodeID, after.AttemptToken,
		after.AgentID, after.EpisodeID, after.AttemptToken, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]QuotaNoticeWork, 0, limit)
	for rows.Next() {
		var q QuotaNoticeWork
		if err := rows.Scan(&q.AgentID, &q.EpisodeID, &q.AttemptToken, &q.Generation, &q.Turn, &q.Key, &q.Retired); err != nil {
			return nil, err
		}
		items = append(items, q)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
