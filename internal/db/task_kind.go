package db

import (
	"strings"
	"time"
)

// The kind of a task says who must act. It is stored, so the Tasks page can
// filter by it. The extractor decides it (see extract.Direction*); a manual
// task gets it from its assignee.
const (
	KindOnMe       = "on_me"       // I must do it
	KindAskedByMe  = "asked_by_me" // I asked somebody else
	KindTeamClient = "team_client" // in a client chat, a client asked the team
)

// taskKindBackfillKey marks that old tasks got their kind once.
const taskKindBackfillKey = "tasks_kind_backfill_v1"

// Me is the account owner, in every form their identity takes: the phone JID
// and the LID twin from contacts.
type Me struct {
	JID    string // phone form, e.g. 9665...@s.whatsapp.net
	LID    string // LID form, e.g. 1234@lid ("" when not known)
	digits map[string]bool
}

// jidDigits is the user part of a JID: no server and no device suffix.
func jidDigits(jid string) string {
	if i := strings.IndexAny(jid, "@:"); i >= 0 {
		jid = jid[:i]
	}
	return jid
}

// LoadMe reads the account owner from sync_state (own_jid) and the LID twin
// from contacts.
func (s *Store) LoadMe() Me {
	m := Me{digits: map[string]bool{}}
	m.JID, _, _ = s.GetSyncState(OwnJIDKey)
	if m.JID == "" {
		return m
	}
	d := jidDigits(m.JID)
	m.digits[d] = true
	var lid string
	s.DB.QueryRow(`SELECT COALESCE(lid,'') FROM contacts
		WHERE jid = ? OR phone = ? ORDER BY lid = '' LIMIT 1`, m.JID, d).Scan(&lid)
	if ld := jidDigits(lid); ld != "" {
		m.digits[ld] = true
		m.LID = ld + "@lid"
	}
	return m
}

// Is says whether a JID (any form) is the account owner.
func (m Me) Is(jid string) bool {
	if jid == "" || len(m.digits) == 0 {
		return false
	}
	return m.digits[jidDigits(jid)]
}

// TaskKindFor is the rule the extractor uses for open themes
// (extract.openThemes): assignee is me → on_me; in a client chat, somebody
// else asked → team_client; else asked_by_me.
func (s *Store) TaskKindFor(me Me, assignee, creator, originChat string) string {
	switch {
	case me.Is(assignee):
		return KindOnMe
	case creator != "" && !me.Is(creator) && s.IsClientChat(originChat):
		return KindTeamClient
	default:
		return KindAskedByMe
	}
}

// ManualTaskKind is the kind of a task made or changed by hand: on me when it
// is mine (or nobody's), else asked by me.
func ManualTaskKind(me Me, assignee string) string {
	if assignee == "" || me.Is(assignee) {
		return KindOnMe
	}
	return KindAskedByMe
}

// backfillTaskKinds gives old tasks their kind, once. It needs own_jid; on a
// fresh database without it, it waits for a later start.
func (s *Store) backfillTaskKinds() error {
	if v, _, _ := s.GetSyncState(taskKindBackfillKey); v == "1" {
		return nil
	}
	me := s.LoadMe()
	if me.JID == "" {
		return nil
	}
	rows, err := s.DB.Query(`SELECT id, assignee_jid, creator_jid, origin_chat_jid
		FROM tasks WHERE COALESCE(kind,'') = ''`)
	if err != nil {
		return err
	}
	type row struct {
		id                               int64
		assignee, creator, chatJID, kind string
	}
	var todo []row
	for rows.Next() {
		var r row
		if rows.Scan(&r.id, &r.assignee, &r.creator, &r.chatJID) == nil {
			todo = append(todo, r)
		}
	}
	rows.Close()
	// Work the kinds out before the write, so no read waits on the write.
	for i := range todo {
		todo[i].kind = s.TaskKindFor(me, todo[i].assignee, todo[i].creator, todo[i].chatJID)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	for _, r := range todo {
		if _, err := tx.Exec(`UPDATE tasks SET kind = ? WHERE id = ?`, r.kind, r.id); err != nil {
			tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.PutSyncState(taskKindBackfillKey, "1")
}

// TaskItemLines reads the items out of a description: every line "- text".
// Same rule as extract.ItemLines.
func TaskItemLines(desc string) []string {
	out := []string{}
	for _, l := range strings.Split(desc, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "- ") {
			out = append(out, strings.TrimSpace(l[2:]))
		}
	}
	return out
}

// PersonName is a person's display name: contact name, else push name, else
// business name, else the phone number. Any JID form works.
func (s *Store) PersonName(jid string) string {
	if jid == "" {
		return ""
	}
	d := jidDigits(jid)
	var name, push, biz, phone string
	err := s.DB.QueryRow(`SELECT name, push_name, business_name, phone FROM contacts
		WHERE jid = ?1 OR (lid != '' AND lid IN (?2, ?2 || '@lid')) OR (phone != '' AND phone = ?2)
		ORDER BY (jid = ?1) DESC, (name != '') DESC LIMIT 1`, jid, d).
		Scan(&name, &push, &biz, &phone)
	if err == nil {
		for _, v := range []string{name, push, biz} {
			if strings.TrimSpace(v) != "" {
				return v
			}
		}
		if phone != "" {
			return phone
		}
	}
	if strings.HasSuffix(jid, "@lid") {
		return ""
	}
	return d
}

// ChatName is a chat's display name: the group name, else the chat name, else
// (for a DM) the person's name.
func (s *Store) ChatName(jid string) string {
	if jid == "" {
		return ""
	}
	var name string
	if strings.HasSuffix(jid, "@g.us") {
		s.DB.QueryRow(`SELECT name FROM groups WHERE jid = ?`, jid).Scan(&name)
	}
	if name == "" {
		s.DB.QueryRow(`SELECT name FROM chats WHERE jid = ?`, jid).Scan(&name)
	}
	if name == "" && !strings.HasSuffix(jid, "@g.us") {
		name = s.PersonName(jid)
	}
	return name
}

// enrichTasks fills the computed fields the UI shows: names and items. The
// names are cached for one call, since many tasks share a person or a chat.
func (s *Store) enrichTasks(ts []Task) {
	people := map[string]string{}
	chats := map[string]string{}
	person := func(j string) string {
		if v, ok := people[j]; ok {
			return v
		}
		v := s.PersonName(j)
		people[j] = v
		return v
	}
	for i := range ts {
		t := &ts[i]
		t.Items = TaskItemLines(t.Description)
		t.OwnerName = person(t.AssigneeJID)
		t.RequesterName = person(t.CreatorJID)
		if v, ok := chats[t.OriginChatJID]; ok {
			t.ChatName = v
		} else {
			t.ChatName = s.ChatName(t.OriginChatJID)
			chats[t.OriginChatJID] = t.ChatName
		}
	}
	s.attachMaybeDone(ts)
}

// TaskCounts are the numbers on the Tasks sidebar.
type TaskCounts struct {
	OnMe       int `json:"on_me"`
	AskedByMe  int `json:"asked_by_me"`
	TeamClient int `json:"team_client"`
	Done       int `json:"done"`
	NotATask   int `json:"not_a_task"`
	// Archived counts tasks the 90-day sweep archived. They are not open.
	Archived int `json:"archived"`
	Overdue  int `json:"overdue"`
	DueSoon  int `json:"due_soon"`
	// MaybeDone counts open tasks with proof waiting for a yes or no. The
	// API fills it (CountMaybeDone), with the private-mode rule.
	MaybeDone int `json:"maybe_done"`
}

// CountTasks counts tasks for the sidebar. Open means status is not done or
// cancelled and the task is not rejected. due_soon is the next 3 days. chat
// limits it to one chat (origin or a linked message, both DM forms). keep, when
// not nil, says whether a task may be counted (private mode).
//
// An open task with no kind counts as on_me: that is the default of a manual
// task, and it keeps the three kinds adding up to all open tasks.
func (s *Store) CountTasks(chat string, keep func(id int64, originChat string) bool) (TaskCounts, error) {
	var c TaskCounts
	q := `SELECT id, status, review_status, COALESCE(kind,''), due_at, origin_chat_jid FROM tasks`
	var args []interface{}
	if chat != "" {
		cond, a := s.chatCond(chat)
		q += " WHERE " + cond
		args = a
	}
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	now := time.Now().Unix()
	soon := now + 3*24*3600
	for rows.Next() {
		var id, due int64
		var status, review, kind, origin string
		if rows.Scan(&id, &status, &review, &kind, &due, &origin) != nil {
			continue
		}
		if keep != nil && !keep(id, origin) {
			continue
		}
		if review == ReviewRejected {
			c.NotATask++
			continue
		}
		if status == TaskDone {
			c.Done++
			continue
		}
		if status == TaskCancelled {
			continue
		}
		if status == TaskArchived {
			c.Archived++
			continue
		}
		switch kind {
		case KindOnMe, "":
			c.OnMe++
		case KindAskedByMe:
			c.AskedByMe++
		case KindTeamClient:
			c.TeamClient++
		}
		if due > 0 && due < now {
			c.Overdue++
		} else if due >= now && due <= soon {
			c.DueSoon++
		}
	}
	return c, rows.Err()
}

// HiddenChatForms is every form (phone and LID) of every hidden chat.
func (s *Store) HiddenChatForms() map[string]bool {
	out := map[string]bool{}
	for jid := range s.HiddenChatJIDs() {
		out[jid] = true
		for _, f := range s.ChatTwinForms(jid) {
			out[f] = true
		}
	}
	return out
}

// TasksTouchingChats returns the ids of tasks made in, or with a linked
// message or a suggestion in, any of the chats (exact forms; see
// HiddenChatForms).
func (s *Store) TasksTouchingChats(chats map[string]bool) map[int64]bool {
	out := map[int64]bool{}
	if len(chats) == 0 {
		return out
	}
	args := make([]interface{}, 0, len(chats))
	for c := range chats {
		args = append(args, c)
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rows, err := s.DB.Query(`SELECT id FROM tasks WHERE origin_chat_jid IN (`+ph+`)
		UNION SELECT task_id FROM task_messages WHERE chat_jid IN (`+ph+`)
		UNION SELECT task_id FROM task_suggestions WHERE chat_jid IN (`+ph+`)`,
		append(append(args, args...), args...)...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out[id] = true
		}
	}
	return out
}

// chatCond is a WHERE part for "tasks of this chat": made there, or with a
// linked message there. A DM counts in both its phone and LID forms.
func (s *Store) chatCond(chat string) (string, []interface{}) {
	forms := s.ChatTwinForms(chat)
	if len(forms) == 0 {
		forms = []string{chat}
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(forms)), ",")
	args := make([]interface{}, 0, 2*len(forms))
	for _, f := range forms {
		args = append(args, f)
	}
	for _, f := range forms {
		args = append(args, f)
	}
	return `(origin_chat_jid IN (` + ph + `) OR id IN
		(SELECT task_id FROM task_messages WHERE chat_jid IN (` + ph + `)))`, args
}
