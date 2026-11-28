package main

import (
	"bytes"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

func seed(t *testing.T) (string, int64, int64) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := db.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, _ := st.CreateCircle("A", "", "")
	b, _ := st.CreateCircle("B", "", "")
	st.AddCircleMember(a.ID, db.MemberGroup, "g@g.us")
	st.DB.Exec(`INSERT INTO group_participants (group_jid, jid, phone) VALUES ('g@g.us', '1966511@lid', '966511')`)
	st.DB.Exec(`INSERT INTO circle_members (circle_id, member_type, member_ref, added_at, source)
		VALUES (?, 'contact', '966511@s.whatsapp.net', 1, 'auto')`, a.ID)
	tk, _ := st.CreateTask(&db.Task{Title: "t", OriginChatJID: "g@g.us"})
	// An old copied link to B, and nothing for A.
	st.DB.Exec(`INSERT INTO task_circles (task_id, circle_id, source) VALUES (?, ?, 'legacy')`, tk.ID, b.ID)
	return path, a.ID, tk.ID
}

func snapshot(t *testing.T, path string) string {
	st, err := db.NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var b strings.Builder
	for _, q := range []string{
		`SELECT circle_id || member_type || member_ref || source FROM circle_members ORDER BY 1`,
		`SELECT task_id || ':' || circle_id || source FROM task_circles ORDER BY 1`,
	} {
		rows, _ := st.DB.Query(q)
		for rows.Next() {
			var s string
			rows.Scan(&s)
			b.WriteString(s + "\n")
		}
		rows.Close()
	}
	return b.String()
}

func TestDryRunChangesNothing(t *testing.T) {
	path, _, _ := seed(t)
	before := snapshot(t, path)
	var out bytes.Buffer
	if err := run([]string{"-db", path}, &out); err != nil {
		t.Fatal(err)
	}
	if after := snapshot(t, path); after != before {
		t.Fatalf("dry run changed the database:\n%s\nvs\n%s", before, after)
	}
	for _, w := range []string{"remove 1 auto contact", "chat 1", "dry run: nothing changed"} {
		if !strings.Contains(out.String(), w) {
			t.Fatalf("output misses %q:\n%s", w, out.String())
		}
	}
}

func TestApply(t *testing.T) {
	path, a, task := seed(t)
	var out bytes.Buffer
	if err := run([]string{"-db", path, "-apply"}, &out); err != nil {
		t.Fatal(err)
	}
	st, _ := db.NewStore(path)
	defer st.Close()
	if man, auto := st.ContactSourceCounts(); man != 0 || auto != 0 {
		t.Fatalf("contacts left: manual %d auto %d", man, auto)
	}
	links := st.TaskCircleLinks(task)
	if len(links) != 1 || links[0].CircleID != a || links[0].Source != db.LinkChat {
		t.Fatalf("links %+v", links)
	}
}

// An old database (no source columns yet) must stay old after a dry run:
// the startup migrations run on a snapshot, never on the real file.
func TestDryRunDoesNotMigrate(t *testing.T) {
	path, _, _ := seed(t)
	raw, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`ALTER TABLE circle_members DROP COLUMN source`,
		`ALTER TABLE task_circles DROP COLUMN source`,
		`ALTER TABLE task_circles DROP COLUMN confidence`,
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	cols := func() int {
		var n int
		raw.QueryRow(`SELECT (SELECT COUNT(*) FROM pragma_table_info('circle_members') WHERE name = 'source')
			+ (SELECT COUNT(*) FROM pragma_table_info('task_circles') WHERE name IN ('source','confidence'))`).Scan(&n)
		return n
	}
	defer raw.Close()
	var out bytes.Buffer
	if err := run([]string{"-db", path}, &out); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-db", path, "-home", "1"}, &out); err != nil {
		t.Fatal(err)
	}
	if n := cols(); n != 0 {
		t.Fatalf("dry run migrated the real database (%d new columns)", n)
	}
	if !strings.Contains(out.String(), "dry run: nothing changed") {
		t.Fatalf("no dry run output:\n%s", out.String())
	}
}
