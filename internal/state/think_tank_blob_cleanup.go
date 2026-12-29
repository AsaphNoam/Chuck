package state

import (
	"errors"
	"fmt"
	"os"

	"github.com/AsaphNoam/Chuck/internal/attachment"
)

// ErrThinkTankBlobCleanup accompanies a committed room deletion whose file
// cleanup still needs retry. The journal owns the exact IDs until then.
var ErrThinkTankBlobCleanup = errors.New("room deleted with attachment cleanup pending")

func (s *Store) DrainThinkTankBlobCleanup(commandID string) error {
	if s.home == "" {
		return nil
	}
	type cleanup struct{ command, blob string }
	var after cleanup
	store := attachment.New(s.home)
	var failures error
	for {
		rows, err := s.db.Query(`SELECT command_id, blob_id FROM think_tank_blob_cleanup
WHERE (? = '' OR command_id = ?) AND (command_id, blob_id) > (?, ?)
ORDER BY command_id, blob_id LIMIT 100`, commandID, commandID, after.command, after.blob)
		if err != nil {
			return errors.Join(failures, err)
		}
		var batch []cleanup
		for rows.Next() {
			var pending cleanup
			if err := rows.Scan(&pending.command, &pending.blob); err != nil {
				rows.Close()
				return errors.Join(failures, err)
			}
			batch = append(batch, pending)
		}
		if err := closeRows(rows, "room attachment cleanup"); err != nil {
			return errors.Join(failures, err)
		}
		for _, pending := range batch {
			after = pending
			err := store.Remove(ThinkTankAttachmentKey(pending.command), pending.blob)
			if err != nil && !os.IsNotExist(err) {
				failures = errors.Join(failures, fmt.Errorf("remove room goal blob %s: %w", pending.blob, err))
				continue
			}
			if _, err := s.db.Exec(`DELETE FROM think_tank_blob_cleanup WHERE command_id = ? AND blob_id = ?`, pending.command, pending.blob); err != nil {
				return errors.Join(failures, err)
			}
		}
		if len(batch) < 100 {
			return failures
		}
	}
}
