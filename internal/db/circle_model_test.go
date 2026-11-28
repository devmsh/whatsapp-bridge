package db_test

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

const cmMe = "966500000001@s.whatsapp.net"

// modelFixture builds:
//
//	A (group gA), B (group gB), P > C (P has group gP, C has group gC),
//	gBig in B with 60 people, gLeft in B (left), gHidden in B (hidden).
//
// People:
//
//	p1: gA only                 -> fully in A
//	p2: gA and gB               -> shared
//	p3: gP and gC (nested)      -> fully in C (a sub-circle and its parent are one)
//	p4: gA, and gBig            -> fully in A (a big group says nothing)
//	p5: gA and gB, manual in B  -> fully in B (by hand)
//	p6: gA, gLeft, gHidden      -> fully in A (left and hidden groups do not count)
//	me: in every group          -> never a person
type modelFixture struct {
	st            *db.Store
	a, b, p, c    *db.Circle
	p1, p2, p3    string
	p4, p5, p6    string
	p1LID, p2Chat string
}

func addGroup(t *testing.T, st *db.Store, circleID int64, jid string, people ...string) {
	t.Helper()
	st.DB.Exec(`INSERT OR IGNORE INTO groups (jid, name) VALUES (?, ?)`, jid, "G "+jid)
	st.StoreChat(&db.Chat{JID: jid, Name: "G " + jid, LastMessageAt: 1})
	if circleID != 0 {
		if err := st.AddCircleMember(circleID, db.MemberGroup, jid); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range append(people, cmMe) {
		// Participants are @lid with the phone beside it, like WhatsApp sends.
		lid := "9" + p[:len(p)-len("@s.whatsapp.net")] + "@lid"
		phone := p[:len(p)-len("@s.whatsapp.net")]
		if _, err := st.DB.Exec(`INSERT OR IGNORE INTO group_participants (group_jid, jid, phone) VALUES (?,?,?)`,
			jid, lid, phone); err != nil {
			t.Fatal(err)
		}
	}
}

func newModelFixture(t *testing.T) *modelFixture {
	st := newTestStore(t)
	st.PutSyncState(db.OwnJIDKey, cmMe)
	f := &modelFixture{st: st,
		p1: "966511111111@s.whatsapp.net", p2: "966522222222@s.whatsapp.net",
		p3: "966533333333@s.whatsapp.net", p4: "966544444444@s.whatsapp.net",
		p5: "966555555555@s.whatsapp.net", p6: "966566666666@s.whatsapp.net"}
	f.p1LID = "9966511111111@lid"
	f.a, _ = st.CreateCircle("A", "", "")
	f.b, _ = st.CreateCircle("B", "", "")
	f.p, _ = st.CreateCircle("P", "", "")
	f.c, _ = st.CreateCircle("C", "", "")
	if err := st.AddCircleMember(f.p.ID, db.MemberCircle, fmt.Sprint(f.c.ID)); err != nil {
		t.Fatal(err)
	}
	addGroup(t, st, f.a.ID, "gA@g.us", f.p1, f.p2, f.p4, f.p5, f.p6)
	addGroup(t, st, f.b.ID, "gB@g.us", f.p2, f.p5)
	addGroup(t, st, f.p.ID, "gP@g.us", f.p3)
	addGroup(t, st, f.c.ID, "gC@g.us", f.p3)
	big := []string{f.p4}
	for i := 0; i < 60; i++ {
		big = append(big, fmt.Sprintf("9665900000%02d@s.whatsapp.net", i))
	}
	addGroup(t, st, f.b.ID, "gBig@g.us", big...)
	addGroup(t, st, f.b.ID, "gLeft@g.us", f.p6)
	st.DB.Exec(`UPDATE groups SET left_at = 5 WHERE jid = 'gLeft@g.us'`)
	addGroup(t, st, f.b.ID, "gHidden@g.us", f.p6)
	st.HideChat("gHidden@g.us")
	if err := st.AddCircleMember(f.b.ID, db.MemberContact, f.p5); err != nil {
		t.Fatal(err)
	}
	// DM chats: p1 under its @lid form, p2 under its phone form.
	st.StoreChat(&db.Chat{JID: f.p1LID, LastMessageAt: 2})
	st.StoreChat(&db.Chat{JID: f.p2, LastMessageAt: 2})
	st.StoreChat(&db.Chat{JID: f.p5, LastMessageAt: 2})
	return f
}

func TestCircleModelFullyInVsShared(t *testing.T) {
	f := newModelFixture(t)
	m, err := f.st.LoadCircleModel()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		jid    string
		home   []int64
		shared bool
	}{
		{"one circle", f.p1, []int64{f.a.ID}, false},
		{"two circles", f.p2, []int64{}, true},
		{"nested counts as one", f.p3, []int64{f.c.ID}, false},
		{"big group ignored", f.p4, []int64{f.a.ID}, false},
		{"manual contact stays", f.p5, []int64{f.b.ID}, false},
		{"left and hidden groups ignored", f.p6, []int64{f.a.ID}, false},
	}
	for _, c := range cases {
		p := m.Person(c.jid)
		if p == nil {
			t.Fatalf("%s: no person for %s", c.name, c.jid)
		}
		if !reflect.DeepEqual(p.Home, c.home) || p.Shared() != c.shared {
			t.Errorf("%s: home %v shared %v, want %v %v", c.name, p.Home, p.Shared(), c.home, c.shared)
		}
	}
	// The @lid form is the same person.
	if p := m.Person(f.p1LID); p == nil || p.Key != f.p1 {
		t.Fatalf("lid form not merged: %+v", p)
	}
	if m.Person(cmMe) != nil {
		t.Fatal("the account owner must never be a person")
	}
}

func TestDMBelongsOnlyWhenFullyIn(t *testing.T) {
	f := newModelFixture(t)
	jids, err := f.st.FlattenCircleChats(f.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, j := range jids {
		got[j] = true
	}
	if !got[f.p1LID] {
		t.Errorf("p1's DM (lid form) must belong to A: %v", jids)
	}
	if got[f.p2] {
		t.Errorf("shared p2's DM must not belong to A: %v", jids)
	}
	if got[f.p5] {
		t.Errorf("p5 is in B by hand, not in A: %v", jids)
	}
	jb, _ := f.st.FlattenCircleChats(f.b.ID)
	sort.Strings(jb)
	hasP5 := false
	for _, j := range jb {
		if j == f.p5 {
			hasP5 = true
		}
		if j == f.p2 {
			t.Errorf("shared p2's DM must not belong to B")
		}
	}
	if !hasP5 {
		t.Errorf("manual p5 must be in B: %v", jb)
	}
	m, _ := f.st.LoadCircleModel()
	if got := m.DMCircles(f.p2); len(got) != 0 {
		t.Errorf("DMCircles(shared) = %v", got)
	}
}

func TestAddGroupDoesNotAddPeople(t *testing.T) {
	st := newTestStore(t)
	c, _ := st.CreateCircle("X", "", "")
	st.DB.Exec(`INSERT INTO group_participants (group_jid, jid, phone) VALUES ('g@g.us', '5@lid', '5')`)
	if _, err := st.AddMembers(c.ID, []db.NewMember{{Type: db.MemberGroup, Ref: "g@g.us"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddCircleMember(c.ID, db.MemberGroup, "g2@g.us"); err != nil {
		t.Fatal(err)
	}
	ms, _ := st.GetCircleMembers(c.ID)
	for _, m := range ms {
		if m.MemberType == db.MemberContact {
			t.Fatalf("a group must not bring contacts in: %+v", ms)
		}
	}
}

// TestMigrateContactSources opens an old database (no source columns) and
// checks the split: a contact added with a group it is in is 'auto', any
// other is 'manual'. Old task links the old rule made are 'legacy'.
func TestMigrateContactSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE circles (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, color TEXT NOT NULL DEFAULT '',
			notes TEXT NOT NULL DEFAULT '', keywords TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE circle_members (circle_id INTEGER NOT NULL, member_type TEXT NOT NULL, member_ref TEXT NOT NULL,
			added_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (circle_id, member_type, member_ref))`,
		`CREATE TABLE task_circles (task_id INTEGER NOT NULL, circle_id INTEGER NOT NULL, added_at INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (task_id, circle_id))`,
		`CREATE TABLE group_participants (group_jid TEXT NOT NULL, jid TEXT NOT NULL, phone TEXT NOT NULL DEFAULT '',
			lid TEXT NOT NULL DEFAULT '', is_admin INTEGER NOT NULL DEFAULT 0, is_super_admin INTEGER NOT NULL DEFAULT 0,
			display_name TEXT NOT NULL DEFAULT '', error_code INTEGER NOT NULL DEFAULT 0, updated_at INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (group_jid, jid))`,
		`INSERT INTO circles (id, name) VALUES (1, 'A')`,
		`INSERT INTO circle_members VALUES (1, 'group', 'g@g.us', 1000)`,
		`INSERT INTO group_participants (group_jid, jid, phone) VALUES ('g@g.us', '107@lid', '7'), ('g@g.us', '108@lid', '8')`,
		`INSERT INTO circle_members VALUES (1, 'contact', '7@s.whatsapp.net', 1001)`, // with the group: auto
		`INSERT INTO circle_members VALUES (1, 'contact', '8@s.whatsapp.net', 5000)`, // later, by hand
		`INSERT INTO circle_members VALUES (1, 'contact', '9@s.whatsapp.net', 1000)`, // same time, not in group
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	raw.Close()
	st, err := db.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	want := map[string]string{"7@s.whatsapp.net": "auto", "8@s.whatsapp.net": "manual", "9@s.whatsapp.net": "manual"}
	ms, _ := st.GetCircleMembers(1)
	for _, m := range ms {
		if m.MemberType == db.MemberContact && want[m.MemberRef] != m.Source {
			t.Errorf("%s: source %q, want %q", m.MemberRef, m.Source, want[m.MemberRef])
		}
	}
	if man, auto := st.ContactSourceCounts(); man != 2 || auto != 1 {
		t.Errorf("counts manual %d auto %d", man, auto)
	}
	// An auto row is not used: 7 is fully in A by its group anyway, and the
	// row can go.
	m, _ := st.LoadCircleModel()
	autos, _ := st.AutoContacts(m)
	if len(autos) != 1 || autos[0].Ref != "7@s.whatsapp.net" || len(autos[0].Home) != 1 {
		t.Fatalf("AutoContacts = %+v", autos)
	}
}

func TestTasksInCircleRollsUp(t *testing.T) {
	f := newModelFixture(t)
	task, _ := f.st.CreateTask(&db.Task{Title: "in C"})
	if err := db.SetTaskCircleLinks(f.st.DB, task.ID, []db.TaskCircleLink{{CircleID: f.c.ID, Source: db.LinkChat}}); err != nil {
		t.Fatal(err)
	}
	if ts, _ := f.st.TasksInCircle(f.p.ID, true); len(ts) != 1 {
		t.Fatalf("parent with subs: %d tasks", len(ts))
	}
	if ts, _ := f.st.TasksInCircle(f.p.ID, false); len(ts) != 0 {
		t.Fatalf("parent without subs: %d tasks", len(ts))
	}
	// A manual pin survives a recompute; computed links are replaced.
	f.st.AddTaskCircle(task.ID, f.a.ID)
	db.SetTaskCircleLinks(f.st.DB, task.ID, nil)
	got := f.st.TaskCircleLinks(task.ID)
	if len(got) != 1 || got[0].CircleID != f.a.ID || got[0].Source != db.LinkManual {
		t.Fatalf("links after recompute: %+v", got)
	}
}

// dropSources turns a migrated database back into an old one, so the next
// NewStore runs migrateCircleSources again.
func dropSources(t *testing.T, raw *sql.DB) {
	t.Helper()
	for _, q := range []string{
		`ALTER TABLE circle_members DROP COLUMN source`,
		`ALTER TABLE task_circles DROP COLUMN source`,
		`ALTER TABLE task_circles DROP COLUMN confidence`,
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
}

// A participant stored only as "<lid>@lid" (no phone) is the same person as
// a contact member stored as the phone JID: the match goes through
// contacts.lid. Old task links the old rule would make are 'legacy', others
// 'manual'.
func TestMigrateContactSourcesLIDTwin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := db.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.CreateCircle("A", "", "")
	b, _ := st.CreateCircle("B", "", "")
	tk, _ := st.CreateTask(&db.Task{Title: "t", OriginChatJID: "g@g.us"})
	for _, q := range []string{
		`INSERT INTO circle_members (circle_id, member_type, member_ref, added_at) VALUES (` + fmt.Sprint(a.ID) + `, 'group', 'g@g.us', 1000)`,
		`INSERT INTO group_participants (group_jid, jid, phone) VALUES ('g@g.us', '110@lid', '')`,
		`INSERT INTO contacts (jid, lid) VALUES ('10@s.whatsapp.net', '110')`,
		`INSERT INTO circle_members (circle_id, member_type, member_ref, added_at) VALUES (` + fmt.Sprint(a.ID) + `, 'contact', '10@s.whatsapp.net', 1001)`,
		`INSERT INTO circle_members (circle_id, member_type, member_ref, added_at) VALUES (` + fmt.Sprint(a.ID) + `, 'contact', '11@s.whatsapp.net', 1001)`,
		fmt.Sprintf(`INSERT INTO task_circles (task_id, circle_id) VALUES (%d, %d), (%d, %d)`, tk.ID, a.ID, tk.ID, b.ID),
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	dropSources(t, st.DB)
	st.Close()

	st, err = db.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	want := map[string]string{"10@s.whatsapp.net": "auto", "11@s.whatsapp.net": "manual"}
	ms, _ := st.GetCircleMembers(a.ID)
	for _, m := range ms {
		if m.MemberType == db.MemberContact && want[m.MemberRef] != m.Source {
			t.Errorf("%s: source %q, want %q", m.MemberRef, m.Source, want[m.MemberRef])
		}
	}
	links := map[int64]string{}
	for _, l := range st.TaskCircleLinks(tk.ID) {
		links[l.CircleID] = l.Source
	}
	if links[a.ID] != db.LinkLegacy || links[b.ID] != db.LinkManual {
		t.Errorf("task links = %v, want A legacy, B manual", links)
	}
}

// A failed step leaves the table as it was, so the next start tries again
// instead of skipping the labelling for good.
func TestMigrateCircleSourcesIsAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := db.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.CreateCircle("A", "", "")
	st.DB.Exec(`INSERT INTO circle_members (circle_id, member_type, member_ref, added_at) VALUES (?, 'group', 'g@g.us', 1000)`, a.ID)
	st.DB.Exec(`INSERT INTO group_participants (group_jid, jid, phone) VALUES ('g@g.us', '17@lid', '7')`)
	st.DB.Exec(`INSERT INTO circle_members (circle_id, member_type, member_ref, added_at) VALUES (?, 'contact', '7@s.whatsapp.net', 1000)`, a.ID)
	dropSources(t, st.DB)
	if _, err := st.DB.Exec(`CREATE TRIGGER fail_update BEFORE UPDATE ON circle_members BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err := db.NewStore(path); err == nil {
		st.Close()
		t.Fatal("NewStore should fail while the update fails")
	}
	raw, _ := sql.Open("sqlite3", path)
	var n int
	raw.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('circle_members') WHERE name = 'source'`).Scan(&n)
	if n != 0 {
		t.Fatal("source column was added although the labelling failed")
	}
	raw.Exec(`DROP TRIGGER fail_update`)
	raw.Close()
	st, err = db.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if man, auto := st.ContactSourceCounts(); man != 0 || auto != 1 {
		t.Fatalf("after retry: manual %d auto %d", man, auto)
	}
}

// A DM hidden in one form (the phone JID) must not come back through its
// other form (@lid) in the circle chat list the AI jobs use.
func TestFlattenCircleChatsDropsHiddenTwin(t *testing.T) {
	f := newModelFixture(t)
	f.st.DB.Exec(`INSERT OR REPLACE INTO contacts (jid, lid) VALUES (?, ?)`, f.p1, "9966511111111")
	before, _ := f.st.FlattenCircleChats(f.a.ID)
	if !contains(before, f.p1LID) {
		t.Fatalf("fixture: p1's @lid DM not in A: %v", before)
	}
	if err := f.st.HideChat(f.p1); err != nil {
		t.Fatal(err)
	}
	after, _ := f.st.FlattenCircleChats(f.a.ID)
	if contains(after, f.p1LID) || contains(after, f.p1) {
		t.Fatalf("hidden DM still in A: %v", after)
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// A person whose circles are all inside the home's tree (two sibling
// sub-circles) is fully in it, not "shared" with no other circle. A shared
// person always has other_circles in the JSON.
func TestCircleHomeSiblingSubsAreFullyIn(t *testing.T) {
	f := newModelFixture(t)
	c2, _ := f.st.CreateCircle("C2", "", "")
	if err := f.st.AddCircleMember(f.p.ID, db.MemberCircle, fmt.Sprint(c2.ID)); err != nil {
		t.Fatal(err)
	}
	p7 := "966577777777@s.whatsapp.net"
	addGroup(t, f.st, f.c.ID, "gC7@g.us", p7)
	addGroup(t, f.st, c2.ID, "gC2@g.us", p7)
	// p7 is also in A's group, so from A they are shared with P's tree.
	addGroup(t, f.st, f.a.ID, "gA7@g.us", p7)

	h, err := f.st.CircleHome(f.p.ID, db.HomeOptions{Subs: true})
	if err != nil {
		t.Fatal(err)
	}
	// From P: p7 touches C, C2 (inside) and A (outside) -> shared with A.
	found := false
	for _, s := range h.People.Shared {
		if len(s.OtherCircles) == 0 {
			t.Errorf("shared person %s has no other circle", s.JID)
		}
		if s.JID == p7 {
			found = true
		}
	}
	if !found {
		t.Fatalf("p7 not shared from P: %+v", h.People)
	}

	// Without the A group, every circle of p7 is inside P: fully in.
	f.st.DB.Exec(`DELETE FROM circle_members WHERE member_ref = 'gA7@g.us'`)
	h, err = f.st.CircleHome(f.p.ID, db.HomeOptions{Subs: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range h.People.Shared {
		if s.JID == p7 {
			t.Fatalf("p7 listed as shared with no other circle: %+v", s)
		}
	}
	in := false
	for _, s := range h.People.FullyIn {
		if s.JID == p7 && s.CircleID == f.p.ID && s.OtherCircles != nil {
			in = true
		}
	}
	if !in {
		t.Fatalf("p7 not fully in P: %+v", h.People.FullyIn)
	}
}

// A task stored on a sub-circle lists the parent in circle_ids_all, so the
// Tasks page can count it the same way the circle home does.
func TestTaskCircleIDsAllRollsUp(t *testing.T) {
	f := newModelFixture(t)
	task, _ := f.st.CreateTask(&db.Task{Title: "in C"})
	db.SetTaskCircleLinks(f.st.DB, task.ID, []db.TaskCircleLink{{CircleID: f.c.ID, Source: db.LinkChat}})
	got, _ := f.st.GetTask(task.ID)
	want := []int64{f.p.ID, f.c.ID}
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if !reflect.DeepEqual(got.CircleIDsAll, want) || !reflect.DeepEqual(got.CircleIDs, []int64{f.c.ID}) {
		t.Fatalf("circle_ids %v, circle_ids_all %v, want %v", got.CircleIDs, got.CircleIDsAll, want)
	}
}
