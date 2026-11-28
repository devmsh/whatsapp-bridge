package db_test

import (
	"fmt"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

// homeTaskChip returns the "in <sub-circle>" chip of a task row.
func homeTaskChip(t *testing.T, h *db.CircleHome, taskID int64) int64 {
	t.Helper()
	for _, r := range h.Tasks {
		if r.ID == taskID {
			return r.CircleID
		}
	}
	t.Fatalf("task %d not on the home", taskID)
	return 0
}

// homeNeedChip returns the chip of a need item of one kind for a chat.
func homeNeedChip(t *testing.T, h *db.CircleHome, kind, jid string) int64 {
	t.Helper()
	for _, n := range h.NeedsYou {
		if n.Kind == kind && n.ChatJID == jid {
			return n.CircleID
		}
	}
	t.Fatalf("no %s item for %s: %+v", kind, jid, h.NeedsYou)
	return 0
}

// The chip of a task uses the leaf rule: a link to a parent is implied by
// a link to its child, so [P, C] is "in C", also when P is the open circle.
// With more leaves, the deepest one wins, not the smaller id.
func TestCircleHomeTaskChipLeafRule(t *testing.T) {
	f := newModelFixture(t)
	g, _ := f.st.CreateCircle("G", "", "") // G > P > C
	if err := f.st.AddCircleMember(g.ID, db.MemberCircle, fmt.Sprint(f.p.ID)); err != nil {
		t.Fatal(err)
	}
	link := func(title string, ids ...int64) int64 {
		task, err := f.st.CreateTask(&db.Task{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ls := []db.TaskCircleLink{}
		for _, id := range ids {
			ls = append(ls, db.TaskCircleLink{CircleID: id, Source: db.LinkChat})
		}
		db.SetTaskCircleLinks(f.st.DB, task.ID, ls)
		return task.ID
	}
	chain := link("chain", f.p.ID, f.c.ID) // a rolled-up parent link
	onlyP := link("only P", f.p.ID)

	h, err := f.st.CircleHome(f.p.ID, db.HomeOptions{Subs: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := homeTaskChip(t, h, chain); got != f.c.ID {
		t.Errorf("from P, task [P, C]: chip %d, want C %d", got, f.c.ID)
	}
	if got := homeTaskChip(t, h, onlyP); got != 0 {
		t.Errorf("from P, task [P]: chip %d, want none", got)
	}

	// From G, neither P nor C is the open circle: C (the leaf) wins, not P
	// (the smaller id).
	h, err = f.st.CircleHome(g.ID, db.HomeOptions{Subs: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := homeTaskChip(t, h, chain); got != f.c.ID {
		t.Errorf("from G, task [P, C]: chip %d, want C %d", got, f.c.ID)
	}
	if got := homeTaskChip(t, h, onlyP); got != f.p.ID {
		t.Errorf("from G, task [P]: chip %d, want P %d", got, f.p.ID)
	}
}

// A chat that is a direct member of the open circle gets no chip, even when
// a sub-circle with a smaller id holds it too.
func TestCircleHomeChatChipOpenCircleWins(t *testing.T) {
	f := newModelFixture(t)
	n, _ := f.st.CreateCircle("N", "", "") // N > C, and C has the smaller id
	if err := f.st.AddCircleMember(n.ID, db.MemberCircle, fmt.Sprint(f.c.ID)); err != nil {
		t.Fatal(err)
	}
	now := int64(1_800_000_000)
	dm := func(jid string, circles ...int64) {
		for _, cid := range circles {
			if err := f.st.AddCircleMember(cid, db.MemberContact, jid); err != nil {
				t.Fatal(err)
			}
		}
		f.st.StoreChat(&db.Chat{JID: jid, LastMessageAt: now - 60})
		// The last message is from them: it waits for my reply.
		if err := f.st.StoreMessage(&db.Message{ID: "m-" + jid, ChatJID: jid, Sender: jid,
			Content: "hi", Timestamp: now - 60}); err != nil {
			t.Fatal(err)
		}
	}
	both := "966588888888@s.whatsapp.net"
	onlyC := "966599999999@s.whatsapp.net"
	dm(both, f.c.ID, n.ID)
	dm(onlyC, f.c.ID)

	h, err := f.st.CircleHome(n.ID, db.HomeOptions{Subs: true, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if got := homeNeedChip(t, h, "awaiting_reply", both); got != 0 {
		t.Errorf("chat in N and C, from N: chip %d, want none", got)
	}
	if got := homeNeedChip(t, h, "awaiting_reply", onlyC); got != f.c.ID {
		t.Errorf("chat only in C, from N: chip %d, want C %d", got, f.c.ID)
	}
}
