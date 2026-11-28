package main

import (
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

func TestMergeKeepsOnMeAndTheBestFields(t *testing.T) {
	st, err := db.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	// The oldest is asked by me; the newer one is on me, accepted, with a
	// due date and a higher priority.
	old, _ := st.CreateTask(&db.Task{Title: "سكوب أوف ورك", OriginChatJID: alaa,
		OriginMessageID: "M1", AssigneeJID: alaa, CreatorJID: me, Kind: extract.DirAskedByMe,
		Description: "- one", Priority: "normal", ReviewStatus: db.ReviewPending, Confidence: 0.6})
	newer, _ := st.CreateTask(&db.Task{Title: "سكوب اوف ورك", OriginChatJID: alaa,
		OriginMessageID: "M2", AssigneeJID: me, CreatorJID: alaa, Kind: extract.DirOnMe,
		Description: "- two", Priority: "high", ReviewStatus: db.ReviewAccepted, Confidence: 0.9,
		DueAt: 1800000000})
	// Not the same work: another title.
	other, _ := st.CreateTask(&db.Task{Title: "عقد آخر", OriginChatJID: alaa,
		AssigneeJID: me, Kind: extract.DirOnMe, Description: "- x", ReviewStatus: db.ReviewPending})

	if n, err := Run(st.DB, false, io.Discard); err != nil || n != 1 {
		t.Fatalf("dry run: sets=%d err=%v, want 1", n, err)
	}
	if got, _ := st.GetTask(newer.ID); got == nil {
		t.Fatalf("the dry run changed the DB")
	}
	if _, err := Run(st.DB, true, io.Discard); err != nil {
		t.Fatalf("apply: %v", err)
	}

	got, _ := st.GetTask(old.ID)
	if got == nil {
		t.Fatalf("the oldest theme should be kept")
	}
	if got.Kind != extract.DirOnMe || got.AssigneeJID != me || got.CreatorJID != alaa {
		t.Errorf("want on_me for me from Alaa, got kind=%q assignee=%q creator=%q",
			got.Kind, got.AssigneeJID, got.CreatorJID)
	}
	if got.ReviewStatus != db.ReviewAccepted || got.Priority != "high" ||
		got.DueAt != 1800000000 || got.Confidence != 0.9 {
		t.Errorf("fields not taken: review=%q priority=%q due=%d conf=%v",
			got.ReviewStatus, got.Priority, got.DueAt, got.Confidence)
	}
	if len(extract.ItemLines(got.Description)) != 2 {
		t.Errorf("want 2 items, got %q", got.Description)
	}
	var n int
	st.DB.QueryRow(`SELECT COUNT(*) FROM task_messages WHERE task_id = ? AND message_id = 'M2'`, old.ID).Scan(&n)
	if n == 0 {
		t.Errorf("the merged theme's message link did not move")
	}
	if g, _ := st.GetTask(newer.ID); g != nil {
		t.Errorf("the merged theme should be gone")
	}
	if g, _ := st.GetTask(other.ID); g == nil {
		t.Errorf("a theme with another title was touched")
	}
	if n, _ := Run(st.DB, false, io.Discard); n != 0 {
		t.Errorf("a second run still finds %d set(s)", n)
	}
}

// The same title weeks apart is other work: no merge. Close in time: merge.
func TestMergeOnlyCloseInTime(t *testing.T) {
	st, err := db.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()
	day := int64(24 * 3600)
	base := int64(1790000000)
	msg := func(id string, ts int64) {
		if _, err := st.DB.Exec(`INSERT INTO messages (id, chat_jid, sender, timestamp) VALUES (?, ?, ?, ?)`,
			id, alaa, alaa, ts); err != nil {
			t.Fatalf("message: %v", err)
		}
	}
	msg("A1", base)
	msg("A2", base+26*day)
	msg("A3", base+29*day)
	a, _ := st.CreateTask(&db.Task{Title: "سكوب أوف ورك", OriginChatJID: alaa, OriginMessageID: "A1",
		AssigneeJID: me, Kind: extract.DirOnMe, Description: "- one", ReviewStatus: db.ReviewPending})
	b, _ := st.CreateTask(&db.Task{Title: "سكوب أوف ورك", OriginChatJID: alaa, OriginMessageID: "A2",
		AssigneeJID: alaa, CreatorJID: me, Kind: extract.DirAskedByMe, Description: "- two", ReviewStatus: db.ReviewPending})
	c, _ := st.CreateTask(&db.Task{Title: "سكوب أوف ورك", OriginChatJID: alaa, OriginMessageID: "A3",
		AssigneeJID: me, Kind: extract.DirOnMe, Description: "- three", ReviewStatus: db.ReviewPending})

	if _, err := Run(st.DB, true, io.Discard); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if g, _ := st.GetTask(a.ID); g == nil || len(extract.ItemLines(g.Description)) != 1 {
		t.Errorf("the theme 26 days older must stay alone, got %+v", g)
	}
	if g, _ := st.GetTask(b.ID); g == nil || len(extract.ItemLines(g.Description)) != 2 {
		t.Errorf("the two themes 3 days apart must merge into #%d, got %+v", b.ID, g)
	}
	if g, _ := st.GetTask(c.ID); g != nil {
		t.Errorf("#%d should be merged", c.ID)
	}
}
