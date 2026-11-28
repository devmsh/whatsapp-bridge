package db_test

import (
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

func TestIsModelError(t *testing.T) {
	for _, s := range []string{
		"Claude Code returned an error result: You've hit your session limit",
		"  query failed: boom",
		"Failed to authenticate. API Error: 401",
	} {
		if !db.IsModelError(s) {
			t.Errorf("want error for %q", s)
		}
	}
	for _, s := range []string{"", "A group for the MoFA rollout.", "The query failed twice last week."} {
		if db.IsModelError(s) {
			t.Errorf("want no error for %q", s)
		}
	}
}

func TestClearModelErrors(t *testing.T) {
	st := newTestStore(t)
	// Two bad auto rows, one good auto row, one manual row that looks bad
	// (the user typed it, so it stays).
	if err := st.SaveProfileResult("contact", "a", "Claude Code returned an error result: limit", db.ProfileOK, "", 3); err != nil {
		t.Fatal(err)
	}
	st.SaveProfileResult("group", "b", "Failed to authenticate. API Error: 401", db.ProfileOK, "", 3)
	st.SaveProfileResult("group", "c", "Team chat for the launch.", db.ProfileOK, "", 3)
	st.SaveProfileManual("contact", "d", "query failed is my note")
	st.DB.Exec(`INSERT INTO circle_digests (circle_id, summary) VALUES (1, 'Claude Code returned an error result: x'), (2, 'All calm today.')`)

	p, d, err := db.ClearModelErrors(st.DB)
	if err != nil {
		t.Fatal(err)
	}
	if p != 2 || d != 1 {
		t.Fatalf("cleared profiles=%d digests=%d, want 2 and 1", p, d)
	}
	a, _ := st.GetProfile("contact", "a")
	if a.Description != "" || a.Status != db.ProfileError || a.Error == "" {
		t.Errorf("bad row not cleared: %+v", a)
	}
	if c, _ := st.GetProfile("group", "c"); c.Description != "Team chat for the launch." {
		t.Errorf("good row changed: %+v", c)
	}
	if m, _ := st.GetProfile("contact", "d"); m.Description != "query failed is my note" {
		t.Errorf("manual row changed: %+v", m)
	}
	var n int
	st.DB.QueryRow(`SELECT COUNT(*) FROM circle_digests`).Scan(&n)
	if n != 1 {
		t.Errorf("digests left = %d, want 1", n)
	}
	// Second run changes nothing.
	if p, d, _ := db.ClearModelErrors(st.DB); p+d != 0 {
		t.Errorf("second run changed %d rows", p+d)
	}
}

func TestSaveProfileErrorKeepsPurpose(t *testing.T) {
	st := newTestStore(t)
	st.SaveProfileResult("group", "a", "Team chat for the launch.", db.ProfileOK, "", 3)
	before, _ := st.GetProfile("group", "a")
	if err := st.SaveProfileError("group", "a", "Claude Code returned an error result: limit", 5); err != nil {
		t.Fatal(err)
	}
	a, _ := st.GetProfile("group", "a")
	if a.Description != "Team chat for the launch." || a.Status != db.ProfileError || a.Error == "" {
		t.Errorf("purpose not kept: %+v", a)
	}
	if a.GeneratedAt != before.GeneratedAt {
		t.Errorf("generated_at changed: %d -> %d", before.GeneratedAt, a.GeneratedAt)
	}
	// A new row starts empty.
	st.SaveProfileError("group", "b", "query failed: boom", 2)
	if b, _ := st.GetProfile("group", "b"); b == nil || b.Description != "" || b.Status != db.ProfileError {
		t.Errorf("new error row: %+v", b)
	}
}
