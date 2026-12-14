package db

import (
	"fmt"
	"time"
)

// TaskArchiveAfter is how long an open task can live with no action before
// the sweep archives it: 90 days.
const TaskArchiveAfter = 90 * 24 * time.Hour

// taskAgeStartSQL is the time a task's age starts, in unix seconds, for a
// row of "tasks". It is the time of the original chat message (the origin
// message). When that message is missing it is the earliest linked message
// (an 'origin' link first, then any link). With no message at all it is
// created_at. A "bring back" (revived_at) starts the age again, so the
// later of the two wins.
const taskAgeStartSQL = `MAX(COALESCE(
		(SELECT MIN(m.timestamp) FROM messages m
		  WHERE m.chat_jid = tasks.origin_chat_jid AND m.id = tasks.origin_message_id),
		(SELECT MIN(m.timestamp) FROM task_messages tm
		  JOIN messages m ON m.id = tm.message_id AND m.chat_jid = tm.chat_jid
		  WHERE tm.task_id = tasks.id AND tm.role = 'origin'),
		(SELECT MIN(m.timestamp) FROM task_messages tm
		  JOIN messages m ON m.id = tm.message_id AND m.chat_jid = tm.chat_jid
		  WHERE tm.task_id = tasks.id),
		tasks.created_at), tasks.revived_at)`

// ArchiveStaleTasks archives every open or in-progress task whose age is
// over 90 days at time now (unix seconds). Done and cancelled tasks are not
// touched. Rejected tasks ("not a task") are left alone too: they are
// already hidden. It returns how many tasks it archived.
func (s *Store) ArchiveStaleTasks(now int64) (int, error) {
	cutoff := now - int64(TaskArchiveAfter/time.Second)
	res, err := s.DB.Exec(`UPDATE tasks SET status = ?, archived_at = ?, updated_at = ?
		WHERE status IN ('open','in_progress') AND review_status != 'rejected'
		  AND `+taskAgeStartSQL+` < ?`,
		TaskArchived, now, now, cutoff)
	if err != nil {
		return 0, fmt.Errorf("archive stale tasks: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// BringBackTask moves an archived task back to open. The task gets 90 new
// days from now: revived_at = now. It returns false when the task is not
// archived (nothing changed).
func (s *Store) BringBackTask(id int64) (bool, error) {
	now := time.Now().Unix()
	res, err := s.DB.Exec(`UPDATE tasks SET status = ?, archived_at = 0, revived_at = ?, updated_at = ?
		WHERE id = ? AND status = ?`, TaskOpen, now, now, id, TaskArchived)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
