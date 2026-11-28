package db_test

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

// archiveFixture: Top > Mid > Leaf, and Other at the top. Mid has group gM
// with person pM (so pM is fully in Mid).
func archiveFixture(t *testing.T) (st *db.Store, top, mid, leaf, other *db.Circle) {
	t.Helper()
	st = newTestStore(t)
	st.PutSyncState(db.OwnJIDKey, cmMe)
	top, _ = st.CreateCircle("Top", "", "")
	mid, _ = st.CreateCircle("Mid", "", "")
	leaf, _ = st.CreateCircle("Leaf", "", "")
	other, _ = st.CreateCircle("Other", "", "")
	st.AddCircleMember(top.ID, db.MemberCircle, fmt.Sprint(mid.ID))
	st.AddCircleMember(mid.ID, db.MemberCircle, fmt.Sprint(leaf.ID))
	addGroup(t, st, mid.ID, "gm@g.us", "966570000001@s.whatsapp.net")
	return
}

func TestArchiveMovesChildrenUpAndRestores(t *testing.T) {
	st, top, mid, leaf, _ := archiveFixture(t)
	res, err := st.ArchiveCircle(mid.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.ArchivedAt == 0 || !slices.Equal(res.MovedUp, []int64{leaf.ID}) {
		t.Fatalf("result %+v", res)
	}
	// Leaf now sits under Top; Mid has no sub-circle; Mid keeps its parent row.
	members, _ := st.GetCircleMembers(top.ID)
	got := map[string]bool{}
	for _, m := range members {
		got[m.MemberRef] = true
	}
	if !got[fmt.Sprint(leaf.ID)] || !got[fmt.Sprint(mid.ID)] {
		t.Fatalf("top members %+v", members)
	}
	if ms, _ := st.GetCircleMembers(mid.ID); len(ms) != 1 || ms[0].MemberType != db.MemberGroup {
		t.Fatalf("mid members %+v (its group must stay)", ms)
	}
	c, _ := st.GetCircle(mid.ID)
	if c == nil || c.ArchivedAt == 0 {
		t.Fatalf("mid %+v", c)
	}
	// A second archive changes nothing.
	again, _ := st.ArchiveCircle(mid.ID)
	if again.ArchivedAt != res.ArchivedAt || len(again.MovedUp) != 0 {
		t.Fatalf("again %+v", again)
	}

	// The graph: Mid stands alone, Leaf is under Top.
	g, _ := st.LoadCircleGraph()
	if !g.Archived(mid.ID) || len(g.Parents[mid.ID]) != 0 || !slices.Equal(g.Children[top.ID], []int64{leaf.ID}) {
		t.Fatalf("graph parents %v children %v", g.Parents, g.Children)
	}

	if err := st.UnarchiveCircle(mid.ID); err != nil {
		t.Fatal(err)
	}
	g, _ = st.LoadCircleGraph()
	if g.Archived(mid.ID) || !slices.Equal(g.Parents[mid.ID], []int64{top.ID}) {
		t.Fatalf("restored graph parents %v", g.Parents)
	}
	if err := st.UnarchiveCircle(9999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unknown circle: %v", err)
	}
	if _, err := st.ArchiveCircle(9999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unknown circle: %v", err)
	}
}

func TestArchiveTopLevelChildrenGoToTop(t *testing.T) {
	st, top, mid, _, _ := archiveFixture(t)
	if _, err := st.ArchiveCircle(top.ID); err != nil {
		t.Fatal(err)
	}
	g, _ := st.LoadCircleGraph()
	if len(g.Parents[mid.ID]) != 0 {
		t.Fatalf("mid must be top level, parents %v", g.Parents[mid.ID])
	}
	if c, _ := st.GetCircle(mid.ID); c.ArchivedAt != 0 {
		t.Fatal("a child must not be archived")
	}
}

func TestArchivedLeftOutOfModelAndLists(t *testing.T) {
	st, _, mid, _, _ := archiveFixture(t)
	pm := "966570000001@s.whatsapp.net"
	m, _ := st.LoadCircleModel()
	if p := m.Person(pm); p == nil || !slices.Equal(p.Home, []int64{mid.ID}) {
		t.Fatalf("before: %+v", p)
	}
	st.ArchiveCircle(mid.ID)
	m, _ = st.LoadCircleModel()
	if p := m.Person(pm); p != nil && len(p.Home)+len(p.Computed) > 0 {
		t.Fatalf("an archived circle claims no one: %+v", p)
	}
	act, _ := st.ListActiveCircles()
	for _, c := range act {
		if c.ID == mid.ID {
			t.Fatal("archived circle in the active list")
		}
	}
	all, _ := st.ListCircles()
	if len(all) != len(act)+1 {
		t.Fatalf("all %d active %d", len(all), len(act))
	}
	// Its chats are still there (nothing deleted), and the home opens.
	chats, _ := st.CircleChats(m, mid.ID, true)
	if len(chats) != 1 || chats[0].JID != "gm@g.us" {
		t.Fatalf("chats %+v", chats)
	}
	// Its own model still counts it, so its own page keeps its people.
	mf, _ := st.LoadCircleModelFor(mid.ID)
	if p := mf.Person(pm); p == nil || !slices.Equal(p.Home, []int64{mid.ID}) {
		t.Fatalf("own model: %+v", p)
	}
	h, err := st.CircleHome(mid.ID, db.HomeOptions{Subs: true})
	if err != nil || h == nil || h.Circle.ArchivedAt == 0 {
		t.Fatalf("home %+v %v", h, err)
	}
	if len(h.Breadcrumb) != 2 || h.Breadcrumb[1].ID != mid.ID {
		t.Fatalf("breadcrumb %+v", h.Breadcrumb)
	}
}

func TestArchivedLeftOutOfParentCounts(t *testing.T) {
	st, top, mid, _, _ := archiveFixture(t)
	tk, _ := st.CreateTask(&db.Task{Title: "in mid", OriginChatJID: "gm@g.us", Kind: db.KindOnMe})
	db.SetTaskCircleLinks(st.DB, tk.ID, []db.TaskCircleLink{{CircleID: mid.ID, Source: db.LinkChat}})
	h, _ := st.CircleHome(top.ID, db.HomeOptions{Subs: true})
	if h.Counts.OpenTasks.Total != 1 {
		t.Fatalf("before: %+v", h.Counts)
	}
	st.ArchiveCircle(mid.ID)
	h, _ = st.CircleHome(top.ID, db.HomeOptions{Subs: true})
	if h.Counts.OpenTasks.Total != 0 {
		t.Fatalf("archived task rolled up: %+v", h.Counts)
	}
	for _, ch := range h.Children {
		if ch.ID == mid.ID {
			t.Fatal("archived circle shown as a sub-circle")
		}
	}
	// The task and its link are kept.
	if ls := st.TaskCircleLinks(tk.ID); len(ls) != 1 || ls[0].CircleID != mid.ID {
		t.Fatalf("links %+v", ls)
	}
	hm, _ := st.CircleHome(mid.ID, db.HomeOptions{Subs: true})
	if hm.Counts.OpenTasks.Total != 1 {
		t.Fatalf("archived home counts %+v", hm.Counts)
	}
}

func TestArchiveMigrationRerun(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "m.db")
	st, err := db.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	// An old database: the circles table has no archived_at yet.
	if _, err := st.DB.Exec(`ALTER TABLE circles DROP COLUMN archived_at`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err = db.NewStore(path); err != nil {
		t.Fatal(err)
	}
	c, _ := st.CreateCircle("X", "", "")
	if _, err := st.ArchiveCircle(c.ID); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st, err = db.NewStore(path) // the ALTER runs again and must do no harm
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got, _ := st.GetCircle(c.ID); got == nil || got.ArchivedAt == 0 {
		t.Fatalf("after reopen %+v", got)
	}
}

// A meeting is not filed into an archived circle: not by its name in the
// title, not by its group chat.
func TestArchivedCircleWinsNoMeeting(t *testing.T) {
	st, _, mid, _, other := archiveFixture(t)
	st.ArchiveCircle(mid.ID)
	m, err := st.CreateMeeting(&db.Meeting{Title: "Mid and Other review"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SyncMeetingCircles(m.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := st.MeetingCircles(m.ID)
	if len(got) != 1 || got[0].ID != other.ID {
		t.Fatalf("meeting circles %+v", got)
	}
}

// An archived circle opened by its URL keeps its people and their DMs: the
// same as before the archive.
func TestArchivedHomeKeepsPeopleAndDMs(t *testing.T) {
	st, _, mid, _, _ := archiveFixture(t)
	pm := "966570000001@s.whatsapp.net"
	st.StoreChat(&db.Chat{JID: pm, Name: "pM", LastMessageAt: 1})
	check := func(when string) {
		t.Helper()
		jids, _ := st.FlattenCircleChats(mid.ID)
		if !slices.Contains(jids, "gm@g.us") || !slices.Contains(jids, pm) {
			t.Fatalf("%s: chats %v", when, jids)
		}
		h, err := st.CircleHome(mid.ID, db.HomeOptions{Subs: true})
		if err != nil || h == nil || len(h.People.FullyIn) != 1 || h.People.FullyIn[0].JID != pm {
			t.Fatalf("%s: people %+v %v", when, h, err)
		}
		cs, _ := st.GetCircleContacts(mid.ID)
		if len(cs) != 1 {
			t.Fatalf("%s: contacts %+v", when, cs)
		}
	}
	check("before")
	st.ArchiveCircle(mid.ID)
	check("after")
}

// Archiving a circle does not push its people into Unsorted chats: the
// people of its groups and the people added by hand stay out the same way.
func TestArchiveDoesNotFloodUnsorted(t *testing.T) {
	st, _, mid, _, _ := archiveFixture(t)
	pm := "966570000001@s.whatsapp.net"
	hand := "966570000002@s.whatsapp.net"
	st.AddCircleMember(mid.ID, db.MemberContact, hand)
	for _, j := range []string{pm, hand} {
		st.StoreChat(&db.Chat{JID: j, Name: j, LastMessageAt: 500})
		if err := st.StoreMessage(&db.Message{ID: "m-" + j, ChatJID: j, Content: "hi", Timestamp: 500}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string) {
		t.Helper()
		got, err := st.UnassignedPeople("")
		if err != nil || len(got) != 0 {
			t.Fatalf("%s: unsorted %+v %v", when, got, err)
		}
	}
	check("before")
	st.ArchiveCircle(mid.ID)
	check("after")
}
