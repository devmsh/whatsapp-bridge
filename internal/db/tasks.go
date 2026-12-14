package db

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Task statuses and link roles.
const (
	TaskOpen       = "open"
	TaskInProgress = "in_progress"
	TaskDone       = "done"
	TaskCancelled  = "cancelled"
	// TaskArchived: an open task with no life for 90 days. The daily sweep
	// sets it (see task_archive.go). It is hidden from the normal lists.
	TaskArchived = "archived"

	RoleOrigin     = "origin"
	RoleCompletion = "completion"
	RoleComment    = "comment"
	RoleAttachment = "attachment"
	RoleRelated    = "related"

	ReviewPending  = "pending_review"
	ReviewAccepted = "accepted"
	ReviewRejected = "rejected"
)

// Task is a work item built on WhatsApp content. It may span multiple chats.
type Task struct {
	ID              int64  `json:"id"`
	Title           string `json:"title"`
	Description     string `json:"description"`
	Status          string `json:"status"`
	Priority        string `json:"priority"`
	AssigneeJID     string `json:"assignee_jid"`
	CreatorJID      string `json:"creator_jid"`
	DueAt           int64  `json:"due_at"`
	CompletedAt     int64  `json:"completed_at"`
	OriginChatJID   string `json:"origin_chat_jid"`
	OriginMessageID string `json:"origin_message_id"`
	ReviewStatus    string `json:"review_status"` // pending_review | accepted | rejected
	// Where an extracted task came from. Evidence is the words that caused it:
	// showing them turns reviewing into a two-second judgement instead of a
	// trip back into the chat.
	Evidence   string  `json:"evidence"`
	Engine     string  `json:"engine"`
	Confidence float64 `json:"confidence"`
	// Kind says who must act: on_me | asked_by_me | team_client, or "" for
	// unknown (see task_kind.go).
	Kind      string `json:"kind"`
	ParentID  *int64 `json:"parent_id,omitempty"` // 2-level hierarchy; nil = top-level
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
	// ArchivedAt is when the sweep archived the task (0 = not archived).
	// RevivedAt is when the user brought it back (0 = never).
	ArchivedAt int64 `json:"archived_at"`
	RevivedAt  int64 `json:"revived_at"`
	// RequestedAt is when the work was asked: the time of the origin message
	// (else the first linked message, else created_at). It is computed.
	RequestedAt  int64   `json:"requested_at"`
	MessageCount int     `json:"message_count"`        // computed
	CircleIDs    []int64 `json:"circle_ids,omitempty"` // computed
	// CircleIDsAll is CircleIDs plus every circle above them. Only the leaf
	// circle is stored; a task of a sub-circle also belongs to its parents.
	// A circle view filters on this so its count matches the circle home
	// (and ?circle=&subs=1).
	CircleIDsAll []int64 `json:"circle_ids_all,omitempty"` // computed
	// CircleLinks are the same circles with how each link was made.
	CircleLinks []TaskCircleLink `json:"circle_links,omitempty"`
	// Computed for the UI: names of the people and the origin chat, and the
	// item lines ("- text") of the description.
	OwnerName     string   `json:"owner_name"`
	RequesterName string   `json:"requester_name"`
	ChatName      string   `json:"chat_name"`
	Items         []string `json:"items"`
	// MaybeDone is proof the task may be finished, waiting for a yes or no
	// (see task_suggestions.go). nil when there is none.
	MaybeDone *MaybeDone `json:"maybe_done"`
}

// TaskMessageLink is a linked message, enriched with its content for display.
type TaskMessageLink struct {
	TaskID     int64  `json:"task_id"`
	ChatJID    string `json:"chat_jid"`
	MessageID  string `json:"message_id"`
	Role       string `json:"role"`
	AddedAt    int64  `json:"added_at"`
	Sender     string `json:"sender,omitempty"`
	SenderName string `json:"sender_name,omitempty"`
	PushName   string `json:"push_name,omitempty"`
	Content    string `json:"content,omitempty"`
	Timestamp  int64  `json:"timestamp,omitempty"`
	IsFromMe   bool   `json:"is_from_me,omitempty"`
	IsGroup    bool   `json:"is_group,omitempty"`
	MediaType  string `json:"media_type,omitempty"`
	MediaPath  string `json:"media_path,omitempty"`
}

func taskColumns() string {
	return `id, title, description, status, priority, assignee_jid, creator_jid,
		due_at, completed_at, origin_chat_jid, origin_message_id, review_status,
		parent_id, COALESCE(evidence,''), COALESCE(engine,''),
		COALESCE(confidence,0), COALESCE(kind,''), created_at, updated_at,
		archived_at, revived_at,
		COALESCE((SELECT MIN(m.timestamp) FROM messages m
		          WHERE m.id = tasks.origin_message_id AND m.chat_jid = tasks.origin_chat_jid),
		         (SELECT MIN(m.timestamp) FROM task_messages tm
		          JOIN messages m ON m.id = tm.message_id AND m.chat_jid = tm.chat_jid
		          WHERE tm.task_id = tasks.id),
		         created_at)`
}

func scanTask(sc scanner, t *Task) error {
	var parent sql.NullInt64
	if err := sc.Scan(&t.ID, &t.Title, &t.Description, &t.Status, &t.Priority, &t.AssigneeJID,
		&t.CreatorJID, &t.DueAt, &t.CompletedAt, &t.OriginChatJID, &t.OriginMessageID,
		&t.ReviewStatus, &parent, &t.Evidence, &t.Engine, &t.Confidence,
		&t.Kind, &t.CreatedAt, &t.UpdatedAt, &t.ArchivedAt, &t.RevivedAt, &t.RequestedAt); err != nil {
		return err
	}
	if parent.Valid {
		v := parent.Int64
		t.ParentID = &v
	}
	return nil
}

// CreateTask inserts a task and an origin link if an origin message is given.
func (s *Store) CreateTask(t *Task) (*Task, error) {
	now := time.Now().Unix()
	t.CreatedAt = now
	t.UpdatedAt = now
	if t.Status == "" {
		t.Status = TaskOpen
	}
	if t.Priority == "" {
		t.Priority = "normal"
	}
	if t.Status == TaskDone && t.CompletedAt == 0 {
		t.CompletedAt = now
	}
	if t.ReviewStatus == "" {
		t.ReviewStatus = ReviewAccepted // manual creates skip review by default
	}
	res, err := s.DB.Exec(`INSERT INTO tasks
		(title, description, status, priority, assignee_jid, creator_jid, due_at, completed_at,
		 origin_chat_jid, origin_message_id, review_status, evidence, engine, confidence,
		 kind, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.Title, t.Description, t.Status, t.Priority, t.AssigneeJID, t.CreatorJID, t.DueAt,
		t.CompletedAt, t.OriginChatJID, t.OriginMessageID, t.ReviewStatus,
		t.Evidence, t.Engine, t.Confidence, t.Kind, t.CreatedAt, t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	t.ID, _ = res.LastInsertId()
	if t.OriginChatJID != "" {
		s.LinkTaskMessage(t.ID, t.OriginChatJID, t.OriginMessageID, RoleOrigin)
	}
	return t, nil
}

// GetTask returns a task with its message count and circle ids.
func (s *Store) GetTask(id int64) (*Task, error) {
	t := &Task{}
	err := scanTask(s.DB.QueryRow(`SELECT `+taskColumns()+` FROM tasks WHERE id = ?`, id), t)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.DB.QueryRow(`SELECT COUNT(*) FROM task_messages WHERE task_id = ?`, id).Scan(&t.MessageCount)
	t.CircleLinks = s.TaskCircleLinks(id)
	t.CircleIDs = linkIDs(t.CircleLinks)
	g, _ := s.LoadCircleGraph()
	t.CircleIDsAll = withAncestors(g, t.CircleIDs)
	one := []Task{*t}
	s.enrichTasks(one)
	*t = one[0]
	return t, nil
}

func (s *Store) scanTaskList(rows *sql.Rows) ([]Task, error) {
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		var t Task
		if err := scanTask(rows, &t); err != nil {
			return out, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	// enrich counts + circles
	g, _ := s.LoadCircleGraph()
	for i := range out {
		s.DB.QueryRow(`SELECT COUNT(*) FROM task_messages WHERE task_id = ?`, out[i].ID).Scan(&out[i].MessageCount)
		out[i].CircleLinks = s.TaskCircleLinks(out[i].ID)
		out[i].CircleIDs = linkIDs(out[i].CircleLinks)
		out[i].CircleIDsAll = withAncestors(g, out[i].CircleIDs)
	}
	s.enrichTasks(out)
	return out, nil
}

// SetTaskParent sets (or clears, when parent is nil) a task's parent. Used by
// the clustering pass and any manual hierarchy edits. Self-reference and
// 2-level depth limits are enforced (a parent can't itself be someone's child).
func (s *Store) SetTaskParent(id int64, parent *int64) error {
	if parent != nil {
		if *parent == id {
			return fmt.Errorf("a task cannot be its own parent")
		}
		// Refuse if the proposed parent is already a child of some other task —
		// keeps the tree exactly 2 levels deep.
		var pp sql.NullInt64
		if err := s.DB.QueryRow(`SELECT parent_id FROM tasks WHERE id = ?`, *parent).Scan(&pp); err == nil && pp.Valid {
			return fmt.Errorf("parent #%d is itself a child of #%d", *parent, pp.Int64)
		}
		// Refuse if THIS task already has children — it can't become a child.
		var hasKids int
		s.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE parent_id = ?)`, id).Scan(&hasKids)
		if hasKids == 1 {
			return fmt.Errorf("task #%d is a parent of other tasks; it can't become a child", id)
		}
	}
	if parent == nil {
		_, err := s.DB.Exec(`UPDATE tasks SET parent_id = NULL, updated_at = ? WHERE id = ?`,
			time.Now().Unix(), id)
		return err
	}
	_, err := s.DB.Exec(`UPDATE tasks SET parent_id = ?, updated_at = ? WHERE id = ?`,
		*parent, time.Now().Unix(), id)
	return err
}

// SetTaskReview moves a task to accepted or rejected. Used by the triage UI.
func (s *Store) SetTaskReview(id int64, review string) error {
	switch review {
	case ReviewPending, ReviewAccepted, ReviewRejected:
	default:
		return fmt.Errorf("invalid review status %q", review)
	}
	_, err := s.DB.Exec(`UPDATE tasks SET review_status = ?, updated_at = ? WHERE id = ?`,
		review, time.Now().Unix(), id)
	return err
}

// CountTasksByReview returns a map review_status -> count (only accepted+pending are typically interesting).
func (s *Store) CountTasksByReview() map[string]int {
	out := map[string]int{}
	rows, err := s.DB.Query(`SELECT review_status, COUNT(*) FROM tasks GROUP BY review_status`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var n int
		if rows.Scan(&k, &n) == nil {
			out[k] = n
		}
	}
	return out
}

// TaskFilter narrows ListTasksFiltered. Empty fields do not filter.
type TaskFilter struct {
	Status   string
	Assignee string
	Kind     string // on_me | asked_by_me | team_client
	// Chat keeps tasks made in this chat or with a linked message in it. A DM
	// counts in both its phone and LID forms.
	Chat string
}

// ListTasks returns tasks, optionally filtered by status and/or assignee.
func (s *Store) ListTasks(status, assignee string) ([]Task, error) {
	return s.ListTasksFiltered(TaskFilter{Status: status, Assignee: assignee})
}

// ListTasksFiltered returns tasks that match every set field of f.
func (s *Store) ListTasksFiltered(f TaskFilter) ([]Task, error) {
	q := `SELECT ` + taskColumns() + ` FROM tasks`
	var conds []string
	var args []interface{}
	if f.Status != "" {
		conds = append(conds, "status = ?")
		args = append(args, f.Status)
	} else {
		// No status asked: every task except archived ones. An archived
		// task shows only when the caller asks for status "archived".
		conds = append(conds, "status != ?")
		args = append(args, TaskArchived)
	}
	if f.Assignee != "" {
		conds = append(conds, "assignee_jid = ?")
		args = append(args, f.Assignee)
	}
	if f.Kind != "" {
		conds = append(conds, "COALESCE(kind,'') = ?")
		args = append(args, f.Kind)
	}
	if f.Chat != "" {
		cond, a := s.chatCond(f.Chat)
		conds = append(conds, cond)
		args = append(args, a...)
	}
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += " ORDER BY (status='done' OR status='cancelled'), COALESCE(NULLIF(due_at,0), 9999999999), updated_at DESC"
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	return s.scanTaskList(rows)
}

// TasksForCircle returns the tasks of a circle and its sub-circles. See
// TasksInCircle.
func (s *Store) TasksForCircle(circleID int64) ([]Task, error) {
	return s.TasksInCircle(circleID, true)
}

// TasksInCircle returns the tasks linked to the circle (task_circles), and,
// with subs, to any circle under it: a task in ZOD is also a task of BIV.
// This is the one rule for the Tasks filter, the circle home and Focus.
// Parents are rolled up here, at read time; they are never stored.
func (s *Store) TasksInCircle(circleID int64, subs bool) ([]Task, error) {
	g, err := s.LoadCircleGraph()
	if err != nil {
		return nil, err
	}
	tree := g.Subtree(circleID, subs)
	placeholders := make([]string, 0, len(tree))
	args := make([]interface{}, 0, len(tree))
	for id := range tree {
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	rows, err := s.DB.Query(`SELECT `+taskColumns()+` FROM tasks WHERE id IN (
		SELECT task_id FROM task_circles WHERE circle_id IN (`+strings.Join(placeholders, ",")+`))
		AND status != 'archived'
		ORDER BY updated_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	return s.scanTaskList(rows)
}

// UpdateTask updates the editable fields and the kind. completed_at follows
// the status.
func (s *Store) UpdateTask(t *Task) error {
	now := time.Now().Unix()
	completedAt := t.CompletedAt
	if t.Status == TaskDone {
		if completedAt == 0 {
			completedAt = now
		}
	} else {
		completedAt = 0
	}
	// Acting on a task accepts it: a pending task that the user edits or
	// marks done is no longer waiting for review.
	//
	// Archive marks (the right side reads the OLD row):
	//   - archived -> open or in_progress is a "bring back": revived_at = now,
	//     so the task gets 90 new days and the next sweep leaves it alone.
	//   - a task that becomes archived gets archived_at = now; one that stays
	//     archived keeps its date; any other status clears archived_at.
	_, err := s.DB.Exec(`UPDATE tasks SET title=?, description=?, status=?, priority=?,
		assignee_jid=?, due_at=?, completed_at=?, kind=?, updated_at=?,
		review_status = CASE WHEN review_status = ? THEN ? ELSE review_status END,
		revived_at = CASE WHEN status = 'archived' AND ? IN ('open','in_progress')
		                  THEN ? ELSE revived_at END,
		archived_at = CASE WHEN ? != 'archived' THEN 0
		                   WHEN status = 'archived' THEN archived_at
		                   ELSE ? END
		WHERE id=?`,
		t.Title, t.Description, t.Status, t.Priority, t.AssigneeJID, t.DueAt, completedAt,
		t.Kind, now, ReviewPending, ReviewAccepted,
		t.Status, now,
		t.Status, now,
		t.ID)
	return err
}

// DeleteTask removes a task and its links (cascade).
func (s *Store) DeleteTask(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM tasks WHERE id = ?`, id)
	return err
}

// LinkTaskMessage links a message (or whole chat) to a task with a role. A
// 'completion' link marks the task done.
func (s *Store) LinkTaskMessage(taskID int64, chatJID, messageID, role string) error {
	if role == "" {
		role = RoleRelated
	}
	_, err := s.DB.Exec(`INSERT OR IGNORE INTO task_messages (task_id, chat_jid, message_id, role, added_at)
		VALUES (?,?,?,?,?)`, taskID, chatJID, messageID, role, time.Now().Unix())
	if err != nil {
		return err
	}
	if role == RoleCompletion {
		now := time.Now().Unix()
		s.DB.Exec(`UPDATE tasks SET status=?, completed_at=CASE WHEN completed_at=0 THEN ? ELSE completed_at END, updated_at=? WHERE id=?`,
			TaskDone, now, now, taskID)
	}
	return nil
}

// UnlinkTaskMessage removes a message link.
func (s *Store) UnlinkTaskMessage(taskID int64, chatJID, messageID, role string) error {
	_, err := s.DB.Exec(`DELETE FROM task_messages WHERE task_id=? AND chat_jid=? AND message_id=? AND role=?`,
		taskID, chatJID, messageID, role)
	return err
}

// GetTaskMessages returns a task's linked messages, enriched with content and
// ordered chronologically.
func (s *Store) GetTaskMessages(taskID int64) ([]TaskMessageLink, error) {
	rows, err := s.DB.Query(`SELECT tm.chat_jid, tm.message_id, tm.role, tm.added_at,
		COALESCE(m.sender,''), COALESCE(m.sender_name,''), COALESCE(m.push_name,''),
		COALESCE(m.content,''), COALESCE(m.timestamp,0), COALESCE(m.is_from_me,0),
		COALESCE(m.is_group,0), COALESCE(m.media_type,''), COALESCE(m.media_path,'')
		FROM task_messages tm
		LEFT JOIN messages m ON m.id = tm.message_id AND m.chat_jid = tm.chat_jid
		WHERE tm.task_id = ?
		ORDER BY COALESCE(m.timestamp, tm.added_at)`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TaskMessageLink{}
	for rows.Next() {
		l := TaskMessageLink{TaskID: taskID}
		if err := rows.Scan(&l.ChatJID, &l.MessageID, &l.Role, &l.AddedAt, &l.Sender, &l.SenderName,
			&l.PushName, &l.Content, &l.Timestamp, &l.IsFromMe, &l.IsGroup, &l.MediaType, &l.MediaPath); err != nil {
			return out, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// --- task <-> circle ---

// TaskCircleLink is one task-to-circle link and how it was made.
type TaskCircleLink struct {
	CircleID   int64   `json:"circle_id"`
	Source     string  `json:"source"` // chat | person | ai | manual | legacy
	Confidence float64 `json:"confidence,omitempty"`
}

func linkIDs(links []TaskCircleLink) []int64 {
	var out []int64
	for _, l := range links {
		out = append(out, l.CircleID)
	}
	return out
}

// withAncestors returns ids plus every circle above them, sorted, no
// repeats. With no graph it is ids.
func withAncestors(g *CircleGraph, ids []int64) []int64 {
	if g == nil || len(ids) == 0 {
		return ids
	}
	set := map[int64]bool{}
	for _, id := range ids {
		set[id] = true
		for a := range g.Ancestors(id) {
			set[a] = true
		}
	}
	out := make([]int64, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// TaskCircleLinks returns a task's circle links.
func (s *Store) TaskCircleLinks(taskID int64) []TaskCircleLink {
	var out []TaskCircleLink
	rows, err := s.DB.Query(`SELECT circle_id, COALESCE(source, 'manual'), COALESCE(confidence, 0)
		FROM task_circles WHERE task_id = ? ORDER BY circle_id`, taskID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var l TaskCircleLink
		if rows.Scan(&l.CircleID, &l.Source, &l.Confidence) == nil {
			out = append(out, l)
		}
	}
	return out
}

// AddTaskCircle pins a task to a circle by hand (source 'manual'). A
// manual link is never removed by a recompute.
func (s *Store) AddTaskCircle(taskID, circleID int64) error {
	_, err := s.DB.Exec(`INSERT INTO task_circles (task_id, circle_id, added_at, source, confidence)
		VALUES (?,?,?,'manual',1)
		ON CONFLICT(task_id, circle_id) DO UPDATE SET source = 'manual', confidence = 1`,
		taskID, circleID, time.Now().Unix())
	return err
}

// RemoveTaskCircle removes one link, whatever made it.
func (s *Store) RemoveTaskCircle(taskID, circleID int64) error {
	_, err := s.DB.Exec(`DELETE FROM task_circles WHERE task_id=? AND circle_id=?`, taskID, circleID)
	return err
}

// Execer is *sql.DB or *sql.Tx.
type Execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// SetTaskCircleLinks replaces a task's computed links with links. Manual
// links stay as they are, and a computed link never overwrites one.
func SetTaskCircleLinks(ex Execer, taskID int64, links []TaskCircleLink) error {
	if _, err := ex.Exec(`DELETE FROM task_circles WHERE task_id = ? AND source != 'manual'`, taskID); err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, l := range links {
		if l.Source == "" || l.Source == LinkManual {
			continue
		}
		if _, err := ex.Exec(`INSERT OR IGNORE INTO task_circles (task_id, circle_id, added_at, source, confidence)
			VALUES (?,?,?,?,?)`, taskID, l.CircleID, now, l.Source, l.Confidence); err != nil {
			return err
		}
	}
	return nil
}
