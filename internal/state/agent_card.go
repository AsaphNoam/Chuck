package state

import (
	"database/sql"
	"errors"
	"fmt"
)

// CardTask is the assigned task an agent card names (FS-02.R91, TS-03.R101).
// WaitingOn counts the watched tasks that have not finished, and is set only
// while the task has yielded to wait for them.
type CardTask struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	WaitingOn int    `json:"waiting_on,omitempty"`
}

// CardTaskForAgent returns the agent's open assigned task, otherwise its latest
// one, or nil when it never had one.
func (s *Store) CardTaskForAgent(agentID string) (*CardTask, error) {
	var task CardTask
	err := s.db.QueryRow(`
SELECT t.display_name, t.state,
  CASE WHEN t.state = ? THEN (
    SELECT COUNT(*) FROM task_waits w JOIN tasks src ON src.task_id = w.source_task_id
    WHERE w.waiting_task_id = t.task_id AND w.wait_version = t.wait_version
      AND src.state NOT IN (?, ?, ?)) ELSE 0 END
FROM tasks t WHERE t.assigned_agent_id = ?
ORDER BY t.state IN (?, ?, ?) ASC, t.updated_at DESC, t.task_id LIMIT 1`,
		TaskWaiting, TaskFinished, TaskInterrupted, TaskDependencyFailed, agentID,
		TaskFinished, TaskInterrupted, TaskDependencyFailed).Scan(&task.Name, &task.State, &task.WaitingOn)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("state: read card task: %w", err)
	}
	return &task, nil
}

func recordReply(db statusExecer, agentID string, at int64) error {
	if _, err := db.Exec(`INSERT INTO agent_replies(agent_id, replied_at) VALUES (?, ?)
ON CONFLICT(agent_id) DO UPDATE SET replied_at = excluded.replied_at`, agentID, at); err != nil {
		return fmt.Errorf("state: record reply: %w", err)
	}
	return nil
}

// MarkReplyOpened records that the reply at repliedAt was on screen. An older
// time never clears a newer reply, and opened_at never moves back (FS-02.R92).
func (s *Store) MarkReplyOpened(agentID string, repliedAt int64) (bool, error) {
	res, err := s.db.Exec(`UPDATE agent_replies SET opened_at = MIN(?, replied_at)
WHERE agent_id = ? AND opened_at < MIN(?, replied_at)`, repliedAt, agentID, repliedAt)
	if err != nil {
		return false, fmt.Errorf("state: mark reply opened: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
