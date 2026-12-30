package state

import (
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

var ErrSideChatCommandConflict = errors.New("state: side chat command id conflict")

// ReserveSideChatChild binds a creation command to a durable child identity.
// The caller owns parent admission and the canonical payload. Reservation
// alone neither accepts the first input nor claims a provider launch.
func (s *Store) ReserveSideChatChild(parentID, commandID, payloadHash string) (string, error) {
	if strings.TrimSpace(commandID) == "" || len(commandID) > 128 {
		return "", errors.New("state: invalid side chat command id")
	}
	if _, err := hex.DecodeString(payloadHash); len(payloadHash) != 64 || err != nil {
		return "", errors.New("state: invalid side chat payload hash")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", fmt.Errorf("state: begin side chat reservation: %w", err)
	}
	defer tx.Rollback()

	var childID, storedHash string
	err = tx.QueryRow(`SELECT child_agent_id, payload_hash FROM side_chat_creations
 WHERE parent_agent_id = ? AND command_id = ?`, parentID, commandID).Scan(&childID, &storedHash)
	if err == nil {
		if storedHash != payloadHash {
			return "", ErrSideChatCommandConflict
		}
		return childID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("state: read side chat reservation: %w", err)
	}

	childID, err = newAgentID(tx)
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(`INSERT INTO side_chat_creations
 (parent_agent_id, command_id, child_agent_id, payload_hash, created_at)
 VALUES (?, ?, ?, ?, ?)`, parentID, commandID, childID, payloadHash, formatTime(timeNow())); err != nil {
		return "", fmt.Errorf("state: reserve side chat child: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("state: commit side chat reservation: %w", err)
	}
	return childID, nil
}
