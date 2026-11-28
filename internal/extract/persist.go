package extract

import (
	"errors"
	"strings"
	"time"

	"whatsapp-bridge-v2/internal/db"
)

// Writing results down, and recording what it cost.
//
// Nothing reaches the task list without review. An extracted task is a
// proposal with a quote attached, and the quote is what makes reviewing it a
// two-second decision rather than a trip back into the conversation.

// RunMeta identifies one run for the record.
type RunMeta struct {
	RunID   string
	Engine  string
	ChatJID string
}

// ErrThemeClosed says the theme is done, cancelled, rejected or gone, so no
// item may be added to it.
var ErrThemeClosed = errors.New("theme is closed")

// RoleEvidence links a theme to the message behind one of its items.
const RoleEvidence = "evidence"

// KeptTheme is a theme that passed every check, ready to write.
type KeptTheme struct {
	// AttachTo is the open task to add the items to; 0 makes a new task.
	AttachTo   int64
	Title      string
	Direction  string
	Priority   string
	Confidence float64
	// Items are the verified items. Item text is in Task.Title, the message
	// in Line.
	Items      []Verified
	OwnerJID   string
	CreatorJID string
	DueAt      int64
	DueText    string
	// Forwards maps an item message id to where it was first seen.
	Forwards map[string][2]string
}

// PersistTheme writes one new theme as ONE task, and links every item's
// message to it.
//
// Circles are inherited, never chosen: a task takes the circles of the chat it
// came from and of the person who has to do it. The same rule meetings use —
// you already filed the group, so the work in it is filed too.
func PersistTheme(store *db.Store, meta RunMeta, th KeptTheme) (*db.Task, error) {
	first := th.Items[0]
	t := &db.Task{
		Title:           th.Title,
		Description:     describeTheme(th),
		Priority:        priority(th.Priority),
		AssigneeJID:     th.OwnerJID,
		CreatorJID:      th.CreatorJID,
		DueAt:           th.DueAt,
		OriginChatJID:   meta.ChatJID,
		OriginMessageID: first.Line.MessageID,
		ReviewStatus:    db.ReviewPending,
		Evidence:        first.Task.Evidence,
		Engine:          meta.Engine,
		Confidence:      th.Confidence,
		// The direction is the stored kind, so the Tasks page can filter by
		// who must act.
		Kind: th.Direction,
	}
	// CreateTask links the first message as the origin, which is what the
	// reviewer clicks to see the conversation.
	created, err := store.CreateTask(t)
	if err != nil {
		return nil, err
	}
	linkItems(store, meta, created.ID, th)
	for _, id := range inheritedCircles(store, meta.ChatJID, th.OwnerJID) {
		_ = store.AddTaskCircle(created.ID, id)
	}
	return created, nil
}

// AppendToTheme adds new items to an open theme. An item whose message is
// already linked to the task is skipped. Review status is left as it is.
//
// Returns how many items were really added.
func AppendToTheme(store *db.Store, meta RunMeta, th KeptTheme) (int, error) {
	task, err := store.GetTask(th.AttachTo)
	if err != nil {
		return 0, err
	}
	if task == nil {
		return 0, ErrThemeClosed
	}
	linked := map[string]bool{}
	links, _ := store.GetTaskMessages(task.ID)
	for _, l := range links {
		linked[l.ChatJID+"|"+l.MessageID] = true
	}
	var fresh []Verified
	for _, v := range th.Items {
		if !linked[meta.ChatJID+"|"+v.Line.MessageID] {
			fresh = append(fresh, v)
		}
	}
	if len(fresh) == 0 {
		return 0, nil
	}
	texts := make([]string, 0, len(fresh))
	for _, v := range fresh {
		texts = append(texts, v.Task.Title)
	}
	// The status check is inside the write, so a theme closed or rejected
	// between the read and now is never grown. updated_at moves, so the
	// theme reads as recent again.
	r, err := store.DB.Exec(`UPDATE tasks SET description = ?, updated_at = ?
		WHERE id = ? AND status IN ('open','in_progress') AND review_status != 'rejected'`,
		AppendItemLines(task.Description, texts), time.Now().Unix(), task.ID)
	if err != nil {
		return 0, err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return 0, ErrThemeClosed
	}
	th.Items = fresh
	linkItems(store, meta, task.ID, th)
	return len(fresh), nil
}

func linkItems(store *db.Store, meta RunMeta, taskID int64, th KeptTheme) {
	for _, v := range th.Items {
		_ = store.LinkTaskMessage(taskID, meta.ChatJID, v.Line.MessageID, RoleEvidence)
		// A forwarded instruction is one piece of work seen twice. Linking the
		// earlier copy keeps both routes to it without making a second task.
		if f, ok := th.Forwards[v.Line.MessageID]; ok && f[0] != "" && f[1] != "" {
			_ = store.LinkTaskMessage(taskID, f[0], f[1], "related")
		}
	}
}

// describeTheme writes the items as lines "- text", and keeps the timing words
// when they named no date, so "بعد السفر" is still on the task.
func describeTheme(th KeptTheme) string {
	texts := make([]string, 0, len(th.Items))
	for _, v := range th.Items {
		texts = append(texts, v.Task.Title)
	}
	out := AppendItemLines("", texts)
	if th.DueText != "" && th.DueAt == 0 {
		out += "\n\nTiming as discussed: " + th.DueText
	}
	return out
}

// ItemLines reads the items back out of a description: every line "- text".
func ItemLines(desc string) []string {
	out := []string{}
	for _, l := range strings.Split(desc, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "- ") {
			out = append(out, strings.TrimSpace(l[2:]))
		}
	}
	return out
}

// AppendItemLines adds item lines after the last existing item line, so any
// other text (timing, the user's own notes) stays where it was.
func AppendItemLines(desc string, items []string) string {
	add := make([]string, 0, len(items))
	for _, it := range items {
		it = strings.TrimSpace(strings.ReplaceAll(it, "\n", " "))
		if it != "" {
			add = append(add, "- "+it)
		}
	}
	if len(add) == 0 {
		return desc
	}
	if strings.TrimSpace(desc) == "" {
		return strings.Join(add, "\n")
	}
	lines := strings.Split(desc, "\n")
	last := -1
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "- ") {
			last = i
		}
	}
	if last < 0 {
		return strings.Join(add, "\n") + "\n\n" + desc
	}
	out := append([]string{}, lines[:last+1]...)
	out = append(out, add...)
	out = append(out, lines[last+1:]...)
	return strings.Join(out, "\n")
}

func priority(hint string) string {
	switch hint {
	case "low", "high":
		return hint
	default:
		return "normal"
	}
}

// inheritedCircles returns the circles of the chat and of the assignee.
func inheritedCircles(store *db.Store, chatJID, ownerJID string) []int64 {
	rows, err := store.DB.Query(`
		SELECT DISTINCT cm.circle_id
		FROM circle_members cm
		WHERE (cm.member_type = 'group' AND cm.member_ref = ?1)
		   OR (cm.member_type = 'contact' AND cm.member_ref IN (
		         ?1, ?2,
		         COALESCE((SELECT c.jid FROM contacts c WHERE c.jid = ?2 OR c.lid = ?2), ''),
		         COALESCE((SELECT c.lid FROM contacts c WHERE c.jid = ?2 OR c.lid = ?2), '')))`,
		chatJID, ownerJID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// RecordCall stores what one model call did. Cost and quality are invisible
// without it.
func RecordCall(store *db.Store, meta RunMeta, kind string, chunk Chunk,
	latency time.Duration, proposed, verified, rejected int) {
	store.DB.Exec(`INSERT INTO extraction_calls
		(run_id, chat_jid, chunk_index, engine, kind, messages, chars,
		 latency_ms, proposed, verified, rejected, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		meta.RunID, meta.ChatJID, chunk.Index, meta.Engine, kind,
		len(chunk.Lines), len(chunk.Rendered), latency.Milliseconds(),
		proposed, verified, rejected, time.Now().Unix())
}

// RecordRejection stores why a proposal was dropped. A model that starts
// fabricating shows up here as bad_quote climbing, long before anyone notices
// the task list has gone strange.
func RecordRejection(store *db.Store, meta RunMeta, p ProposedTask, reason RejectReason) {
	store.DB.Exec(`INSERT INTO extraction_rejections
		(run_id, chat_jid, evidence_id, title, reason, created_at)
		VALUES (?,?,?,?,?,?)`,
		meta.RunID, meta.ChatJID, p.EvidenceID, p.Title, string(reason), time.Now().Unix())
}
