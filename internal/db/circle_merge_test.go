package db_test

import (
	"errors"
	"strconv"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

func mkCircle(t *testing.T, st *db.Store, name string) int64 {
	t.Helper()
	c, err := st.CreateCircle(name, "#fff", "")
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func nest(t *testing.T, st *db.Store, parent, child int64) {
	t.Helper()
	if err := st.AddCircleMember(parent, db.MemberCircle, strconv.FormatInt(child, 10)); err != nil {
		t.Fatal(err)
	}
}

func members(t *testing.T, st *db.Store, id int64) map[string]bool {
	t.Helper()
	ms, err := st.GetCircleMembers(id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, m := range ms {
		out[m.MemberType+":"+m.MemberRef] = true
	}
	return out
}

func countRows(t *testing.T, st *db.Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := st.DB.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func seedTask(t *testing.T, st *db.Store, title string) int64 {
	t.Helper()
	r, err := st.DB.Exec(`INSERT INTO tasks (title) VALUES (?)`, title)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func seedMeeting(t *testing.T, st *db.Store, title string) int64 {
	t.Helper()
	r, err := st.DB.Exec(`INSERT INTO meetings (title) VALUES (?)`, title)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func TestMergeCircleMovesEverythingWithoutDuplicates(t *testing.T) {
	st := newTestStore(t)
	src := mkCircle(t, st, "Sarde")
	dst := mkCircle(t, st, "MoFA")
	other := mkCircle(t, st, "Other")
	nest(t, st, other, src) // another circle links to the source

	st.AddCircleMember(src, db.MemberGroup, "g1@g.us")
	st.AddCircleMember(src, db.MemberContact, "1@s.whatsapp.net")
	st.AddCircleMember(dst, db.MemberContact, "1@s.whatsapp.net") // shared
	st.AddCircleMember(dst, db.MemberGroup, "g2@g.us")
	st.UpdateCircle(src, "Sarde", "#fff", "", []string{"sarde", "Shared"})
	st.UpdateCircle(dst, "MoFA", "#000", "", []string{"mofa", "shared"})

	t1, t2 := seedTask(t, st, "a"), seedTask(t, st, "b")
	st.DB.Exec(`INSERT INTO task_circles (task_id, circle_id) VALUES (?,?),(?,?),(?,?)`, t1, src, t1, dst, t2, src)
	m1 := seedMeeting(t, st, "m")
	st.DB.Exec(`INSERT INTO meeting_circles (meeting_id, circle_id) VALUES (?,?)`, m1, src)

	// A dry run changes nothing.
	pre, err := st.MergeCircle(src, dst, true)
	if err != nil {
		t.Fatal(err)
	}
	if pre.Members != 1 || pre.Tasks != 1 || pre.Meetings != 1 || pre.Keywords != 1 {
		t.Fatalf("dry run counts: %+v", pre)
	}
	if c, _ := st.GetCircle(src); c == nil {
		t.Fatal("dry run deleted the source")
	}

	res, err := st.MergeCircle(src, dst, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Members != 1 || res.Tasks != 1 || res.Meetings != 1 {
		t.Fatalf("counts: %+v", res)
	}
	got := members(t, st, dst)
	want := []string{"group:g1@g.us", "group:g2@g.us", "contact:1@s.whatsapp.net"}
	if len(got) != len(want) {
		t.Fatalf("members = %v", got)
	}
	for _, w := range want {
		if !got[w] {
			t.Fatalf("missing %s in %v", w, got)
		}
	}
	if c, _ := st.GetCircle(src); c != nil {
		t.Fatal("source not deleted")
	}
	if n := countRows(t, st, `SELECT COUNT(*) FROM task_circles WHERE circle_id = ?`, dst); n != 2 {
		t.Fatalf("target tasks = %d, want 2", n)
	}
	if n := countRows(t, st, `SELECT COUNT(*) FROM task_circles WHERE circle_id = ?`, src); n != 0 {
		t.Fatalf("source tasks left = %d", n)
	}
	if n := countRows(t, st, `SELECT COUNT(*) FROM meeting_circles WHERE circle_id = ?`, dst); n != 1 {
		t.Fatalf("target meetings = %d", n)
	}
	if n := countRows(t, st, `SELECT COUNT(*) FROM circle_members WHERE member_type='circle' AND member_ref = ?`,
		strconv.FormatInt(src, 10)); n != 0 {
		t.Fatalf("links to the source left = %d", n)
	}
	c, _ := st.GetCircle(dst)
	if c.Name != "MoFA" || c.Color != "#000" || len(c.Keywords) != 3 {
		t.Fatalf("target = %+v", c)
	}
}

// ZOD is a sub-circle of BIV. Merging it back removes the link.
func TestMergeSubCircleIntoParent(t *testing.T) {
	st := newTestStore(t)
	biv := mkCircle(t, st, "BIV")
	zod := mkCircle(t, st, "ZOD")
	nest(t, st, biv, zod)
	st.AddCircleMember(zod, db.MemberGroup, "zod@g.us")

	res, err := st.MergeCircle(zod, biv, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.WasSubCircle {
		t.Fatal("want WasSubCircle")
	}
	got := members(t, st, biv)
	if !got["group:zod@g.us"] || got["circle:"+strconv.FormatInt(zod, 10)] || len(got) != 1 {
		t.Fatalf("BIV members = %v", got)
	}
}

// ID8 has its own sub-circles. Merged into OneStudio, they move up a level.
func TestMergeCircleWithSubCirclesIntoParent(t *testing.T) {
	st := newTestStore(t)
	one := mkCircle(t, st, "OneStudio")
	id8 := mkCircle(t, st, "ID8")
	sentra := mkCircle(t, st, "Sentra")
	reson8 := mkCircle(t, st, "Reson8")
	mofa := mkCircle(t, st, "MoFA")
	nest(t, st, one, id8)
	nest(t, st, id8, sentra)
	nest(t, st, id8, reson8)
	nest(t, st, sentra, mofa)

	res, err := st.MergeCircle(id8, one, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.SubCircles != 2 {
		t.Fatalf("sub-circles moved = %d", res.SubCircles)
	}
	got := members(t, st, one)
	if len(got) != 2 || !got["circle:"+strconv.FormatInt(sentra, 10)] || !got["circle:"+strconv.FormatInt(reson8, 10)] {
		t.Fatalf("OneStudio members = %v", got)
	}
	// Deeper nesting stays as it was.
	if !members(t, st, sentra)["circle:"+strconv.FormatInt(mofa, 10)] {
		t.Fatal("Sentra lost MoFA")
	}
}

func TestMergeRefusesLoop(t *testing.T) {
	st := newTestStore(t)
	one := mkCircle(t, st, "OneStudio")
	id8 := mkCircle(t, st, "ID8")
	sentra := mkCircle(t, st, "Sentra")
	nest(t, st, one, id8)
	nest(t, st, id8, sentra)

	if _, err := st.MergeCircle(one, sentra, false); !errors.Is(err, db.ErrMergeLoop) {
		t.Fatalf("want ErrMergeLoop, got %v", err)
	}
	if _, err := st.MergeCircle(one, one, false); err == nil {
		t.Fatal("want error merging into itself")
	}
	if c, _ := st.GetCircle(one); c == nil {
		t.Fatal("refused merge deleted the circle")
	}
}

// Other parents of the source now hold the target, unless that makes a loop.
func TestMergeRepointsOtherParents(t *testing.T) {
	st := newTestStore(t)
	target := mkCircle(t, st, "Target")
	src := mkCircle(t, st, "Source")
	keep := mkCircle(t, st, "Keep")
	inside := mkCircle(t, st, "Inside")
	nest(t, st, keep, src)      // Keep holds Source: it will hold Target
	nest(t, st, target, inside) // Target holds Inside ...
	nest(t, st, inside, src)    // ... which holds Source: Inside -> Target is a loop

	pre, err := st.MergeCircle(src, target, true)
	if err != nil {
		t.Fatal(err)
	}
	if pre.Parents != 1 || len(pre.DroppedLinks) != 1 || pre.DroppedLinks[0] != "Inside" {
		t.Fatalf("dry run: %+v", pre)
	}
	if _, err := st.MergeCircle(src, target, false); err != nil {
		t.Fatal(err)
	}
	if !members(t, st, keep)["circle:"+strconv.FormatInt(target, 10)] {
		t.Fatal("Keep must now hold Target")
	}
	if len(members(t, st, inside)) != 0 {
		t.Fatalf("Inside members = %v", members(t, st, inside))
	}
}
