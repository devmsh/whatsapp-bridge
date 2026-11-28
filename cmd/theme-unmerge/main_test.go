package main

import (
	"database/sql"
	"io"
	"path/filepath"
	"testing"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
)

const (
	me   = "966500000009@s.whatsapp.net"
	alaa = "905500000001@s.whatsapp.net"
)

func TestUnmergeFarApartPairOnly(t *testing.T) {
	dir := t.TempDir()
	st, err := db.NewStore(filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()
	day := int64(24 * 3600)
	base := int64(1790000000)
	for _, m := range []struct {
		id string
		ts int64
	}{{"A1", base}, {"A2", base + 26*day}, {"B1", base}, {"B2", base + 3*day}, {"NEW", base + 40*day}} {
		if _, err := st.DB.Exec(`INSERT INTO messages (id, chat_jid, sender, timestamp) VALUES (?, ?, ?, ?)`,
			m.id, alaa, alaa, m.ts); err != nil {
			t.Fatalf("message: %v", err)
		}
	}
	mk := func(title, origin, kind, assignee, desc string) int64 {
		tk, err := st.CreateTask(&db.Task{Title: title, OriginChatJID: alaa, OriginMessageID: origin,
			AssigneeJID: assignee, Kind: kind, Description: desc, Priority: "normal",
			ReviewStatus: db.ReviewPending})
		if err != nil {
			t.Fatalf("CreateTask: %v", err)
		}
		return tk.ID
	}
	k1 := mk("سكوب", "A1", extract.DirOnMe, me, "- scope mine")
	g1 := mk("سكوب", "A2", extract.DirAskedByMe, alaa, "- scope for Selim")
	k2 := mk("فاتورة", "B1", extract.DirOnMe, me, "- invoice a")
	g2 := mk("فاتورة", "B2", extract.DirAskedByMe, alaa, "- invoice b")
	st.DB.Exec(`UPDATE tasks SET updated_at = 100, created_at = 100`)
	st.DB.Exec(`UPDATE task_messages SET added_at = 100`)
	backup := filepath.Join(dir, "backup.db")
	if _, err := st.DB.Exec(`VACUUM INTO ?`, backup); err != nil {
		t.Fatalf("backup: %v", err)
	}

	// The merge, as theme-merge did it: links move, the removed theme goes.
	for _, p := range [][2]int64{{k1, g1}, {k2, g2}} {
		st.DB.Exec(`INSERT OR IGNORE INTO task_messages (task_id, chat_jid, message_id, role, added_at)
			SELECT ?1, chat_jid, message_id, CASE role WHEN 'origin' THEN 'evidence' ELSE role END, added_at
			FROM task_messages WHERE task_id = ?2`, p[0], p[1])
		st.DB.Exec(`DELETE FROM tasks WHERE id = ?`, p[1])
	}
	st.DB.Exec(`UPDATE tasks SET description = '- scope mine' || char(10) || '- scope for Selim' || char(10) || '- later item',
		kind = 'asked_by_me', assignee_jid = ?, priority = 'high', status = 'done' WHERE id = ?`, alaa, k1)
	// A link added after the merge stays.
	st.DB.Exec(`INSERT INTO task_messages (task_id, chat_jid, message_id, role, added_at) VALUES (?, ?, 'NEW', 'evidence', 999999)`, k1, alaa)

	bk, err := sql.Open("sqlite3", "file:"+backup+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer bk.Close()
	pairs := []pair{{k1, g1}, {k2, g2}}
	if n, err := Run(st.DB, bk, pairs, false, io.Discard); err != nil || n != 1 {
		t.Fatalf("dry run: n=%d err=%v, want 1", n, err)
	}
	if g, _ := st.GetTask(g1); g != nil {
		t.Fatalf("the dry run changed the DB")
	}
	if n, err := Run(st.DB, bk, pairs, true, io.Discard); err != nil || n != 1 {
		t.Fatalf("apply: n=%d err=%v", n, err)
	}

	g, _ := st.GetTask(g1)
	if g == nil || g.Kind != extract.DirAskedByMe || g.AssigneeJID != alaa || g.Description != "- scope for Selim" {
		t.Fatalf("removed theme not back as it was: %+v", g)
	}
	k, _ := st.GetTask(k1)
	if k.Kind != extract.DirOnMe || k.AssigneeJID != me || k.Priority != "normal" {
		t.Errorf("kept fields not restored: kind=%q assignee=%q priority=%q", k.Kind, k.AssigneeJID, k.Priority)
	}
	if k.Status != "done" {
		t.Errorf("the done state must stay, got %q", k.Status)
	}
	if got := extract.ItemLines(k.Description); len(got) != 2 || got[1] != "later item" {
		t.Errorf("kept items = %q, want its own and the later one", got)
	}
	count := func(task int64, msg string) int {
		var n int
		st.DB.QueryRow(`SELECT COUNT(*) FROM task_messages WHERE task_id = ? AND message_id = ?`, task, msg).Scan(&n)
		return n
	}
	if count(k1, "A2") != 0 || count(g1, "A2") != 1 || count(k1, "NEW") != 1 || count(k1, "A1") == 0 {
		t.Errorf("links wrong: k1/A2=%d g1/A2=%d k1/NEW=%d k1/A1=%d",
			count(k1, "A2"), count(g1, "A2"), count(k1, "NEW"), count(k1, "A1"))
	}
	if g, _ := st.GetTask(g2); g != nil {
		t.Errorf("the close pair must stay merged")
	}
	if n, _ := Run(st.DB, bk, pairs, true, io.Discard); n != 0 {
		t.Errorf("a second run splits %d again", n)
	}
}

func TestGap(t *testing.T) {
	if g := Gap(snap{First: 10, Last: 50}, snap{First: 30, Last: 40}); g != 0 {
		t.Errorf("overlap gap = %d", g)
	}
	if g := Gap(snap{First: 100, Last: 100}, snap{First: 10, Last: 60}); g != 40 {
		t.Errorf("gap = %d, want 40", g)
	}
}
