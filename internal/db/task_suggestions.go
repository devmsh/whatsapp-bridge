package db

import (
	"fmt"
	"strings"
	"time"
)

// "Maybe done": the completion check found proof that a task is finished,
// but it was not sure enough to close it (confidence 0.5 to 0.8). The task
// stays open with the proof on it, and the user says yes or no with one
// click. The rows live in task_suggestions, not in task_messages: a
// suggestion needs its own confidence, words and status, and a dismissed
// one must stay so the same message never suggests it again.

const (
	SuggestMaybeDone = "maybe_done"

	SuggestPending   = "pending"
	SuggestConfirmed = "confirmed"
	SuggestDismissed = "dismissed"
	// SuggestSuperseded: the task was closed another way while the mark
	// waited, so a reopened task does not show an old mark.
	SuggestSuperseded = "superseded"
)

// MaybeDone is the proof shown on an open task.
type MaybeDone struct {
	ChatJID    string  `json:"chat_jid"`
	MessageID  string  `json:"message_id"`
	Confidence float64 `json:"confidence"`
	Evidence   string  `json:"evidence"`
	// TS is the time of the message (0 when it is not stored).
	TS         int64  `json:"ts"`
	SenderName string `json:"sender_name"`
	IsFromMe   bool   `json:"is_from_me"`
}

// AddMaybeDone saves a "maybe done" suggestion. It returns false when the
// same task and message were suggested before, in any status: a dismissed
// one never comes back.
func (s *Store) AddMaybeDone(taskID int64, chatJID, messageID string, confidence float64, evidence string) (bool, error) {
	if taskID == 0 || chatJID == "" || messageID == "" {
		return false, fmt.Errorf("task, chat and message are needed")
	}
	r, err := s.DB.Exec(`INSERT OR IGNORE INTO task_suggestions
		(task_id, chat_jid, message_id, kind, confidence, evidence, status, created_at)
		VALUES (?,?,?,?,?,?,?,?)`, taskID, chatJID, messageID, SuggestMaybeDone,
		confidence, trimEvidence(evidence), SuggestPending, time.Now().Unix())
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	return n > 0, nil
}

// WasSuggested says this task and message have a suggestion row already.
func (s *Store) WasSuggested(taskID int64, chatJID, messageID string) bool {
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM task_suggestions
		WHERE task_id = ? AND chat_jid = ? AND message_id = ? AND kind = ?`,
		taskID, chatJID, messageID, SuggestMaybeDone).Scan(&n)
	return n > 0
}

// MaybeDoneFor gives the pending suggestion of each open task in ids: the
// newest message when there are more. Tasks with none are left out.
func (s *Store) MaybeDoneFor(ids []int64) map[int64]*MaybeDone {
	out := map[int64]*MaybeDone{}
	if len(ids) == 0 {
		return out
	}
	args := make([]interface{}, 0, len(ids)+2)
	args = append(args, SuggestMaybeDone, SuggestPending)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.DB.Query(`SELECT ts.task_id, ts.chat_jid, ts.message_id, ts.confidence, ts.evidence,
		COALESCE(m.timestamp, 0), COALESCE(m.sender, ''), COALESCE(m.push_name, ''),
		COALESCE(m.is_from_me, 0)
		FROM task_suggestions ts
		JOIN tasks t ON t.id = ts.task_id
		LEFT JOIN messages m ON m.id = ts.message_id AND m.chat_jid = ts.chat_jid
		WHERE ts.kind = ? AND ts.status = ?
		  AND t.status IN ('open', 'in_progress') AND t.review_status != 'rejected'
		  AND ts.task_id IN (`+SQLPlaceholders(len(ids))+`)
		ORDER BY COALESCE(m.timestamp, ts.created_at)`, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	type row struct {
		id     int64
		md     MaybeDone
		sender string
		push   string
	}
	var all []row
	for rows.Next() {
		var r row
		var fromMe int
		if rows.Scan(&r.id, &r.md.ChatJID, &r.md.MessageID, &r.md.Confidence, &r.md.Evidence,
			&r.md.TS, &r.sender, &r.push, &fromMe) != nil {
			continue
		}
		r.md.IsFromMe = fromMe == 1
		all = append(all, r)
	}
	rows.Close()
	// Later rows are newer: they win.
	for _, r := range all {
		md := r.md
		switch {
		case md.IsFromMe:
			md.SenderName = "me"
		case r.sender != "":
			md.SenderName = s.PersonName(r.sender)
		}
		if md.SenderName == "" {
			md.SenderName = r.push
		}
		out[r.id] = &md
	}
	return out
}

// attachMaybeDone fills MaybeDone on the open tasks that have one.
func (s *Store) attachMaybeDone(ts []Task) {
	var ids []int64
	for _, t := range ts {
		if t.Status == TaskOpen || t.Status == TaskInProgress {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	m := s.MaybeDoneFor(ids)
	for i := range ts {
		ts[i].MaybeDone = m[ts[i].ID]
	}
}

// ConfirmMaybeDone closes the task with the suggested message as its
// completion. The task's other pending suggestions are dismissed. It fails
// when the task has no pending suggestion. All writes are one transaction.
func (s *Store) ConfirmMaybeDone(taskID int64) error {
	md := s.MaybeDoneFor([]int64{taskID})[taskID]
	if md == nil {
		return fmt.Errorf("no maybe-done on task %d", taskID)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	if _, err := tx.Exec(`INSERT OR IGNORE INTO task_messages (task_id, chat_jid, message_id, role, added_at)
		VALUES (?,?,?,?,?)`, taskID, md.ChatJID, md.MessageID, RoleCompletion, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tasks SET status=?, completed_at=CASE WHEN completed_at=0 THEN ? ELSE completed_at END,
		updated_at=? WHERE id=?`, TaskDone, now, now, taskID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE task_suggestions SET status = ? WHERE task_id = ? AND kind = ? AND status = ?`,
		SuggestDismissed, taskID, SuggestMaybeDone, SuggestPending); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE task_suggestions SET status = ?
		WHERE task_id = ? AND chat_jid = ? AND message_id = ? AND kind = ?`,
		SuggestConfirmed, taskID, md.ChatJID, md.MessageID, SuggestMaybeDone); err != nil {
		return err
	}
	return tx.Commit()
}

// WasDismissed says the user said "No" to this task and message.
func (s *Store) WasDismissed(taskID int64, chatJID, messageID string) bool {
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM task_suggestions
		WHERE task_id = ? AND chat_jid = ? AND message_id = ? AND kind = ? AND status = ?`,
		taskID, chatJID, messageID, SuggestMaybeDone, SuggestDismissed).Scan(&n)
	return n > 0
}

// SupersedeMaybeDone retires a task's pending marks when it is closed
// another way.
func (s *Store) SupersedeMaybeDone(taskID int64) {
	s.DB.Exec(`UPDATE task_suggestions SET status = ? WHERE task_id = ? AND kind = ? AND status = ?`,
		SuggestSuperseded, taskID, SuggestMaybeDone, SuggestPending)
}

// DismissMaybeDone says "no, not done": every pending suggestion of the task
// goes away, and those messages never suggest it again.
func (s *Store) DismissMaybeDone(taskID int64) error {
	r, err := s.DB.Exec(`UPDATE task_suggestions SET status = ? WHERE task_id = ? AND kind = ? AND status = ?`,
		SuggestDismissed, taskID, SuggestMaybeDone, SuggestPending)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return fmt.Errorf("no maybe-done on task %d", taskID)
	}
	return nil
}

// CountMaybeDone counts open tasks with a pending suggestion. chat limits it
// to one chat (like CountTasks), keep says whether a task may be counted,
// and hidden says a suggestion's chat must not show (private mode).
func (s *Store) CountMaybeDone(chat string, keep func(id int64, originChat string) bool, hidden func(chat string) bool) int {
	q := `SELECT id, origin_chat_jid FROM tasks
		WHERE status IN ('open', 'in_progress') AND review_status != 'rejected'
		  AND id IN (SELECT task_id FROM task_suggestions WHERE kind = ? AND status = ?)`
	args := []interface{}{SuggestMaybeDone, SuggestPending}
	if chat != "" {
		cond, a := s.chatCond(chat)
		q += " AND " + cond
		args = append(args, a...)
	}
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return 0
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var origin string
		if rows.Scan(&id, &origin) != nil {
			continue
		}
		if keep != nil && !keep(id, origin) {
			continue
		}
		ids = append(ids, id)
	}
	rows.Close()
	n := 0
	for _, md := range s.MaybeDoneFor(ids) {
		if hidden != nil && hidden(md.ChatJID) {
			continue
		}
		n++
	}
	return n
}

// trimEvidence keeps a suggestion's words short for storage.
func trimEvidence(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 500 {
		return string(r[:500])
	}
	return s
}
