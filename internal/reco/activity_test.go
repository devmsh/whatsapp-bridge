package reco

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
)

const ownPhone = "966500000001"

type fixture struct {
	t  *testing.T
	st *db.Store
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st, err := db.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &fixture{t, st}
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.st.DB.Exec(q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

// group makes a group with people (phone numbers) and me, and messages
// `daysAgo` days ago.
func (f *fixture) group(jid, name string, daysAgo int, phones ...string) {
	f.t.Helper()
	f.exec(`INSERT INTO groups (jid, name) VALUES (?, ?)`, jid, name)
	for _, p := range append(phones, ownPhone) {
		f.exec(`INSERT INTO group_participants (group_jid, jid, phone) VALUES (?, ?, ?)`, jid, p+"@s.whatsapp.net", p)
	}
	f.msg(jid, daysAgo)
}

var msgN int

func (f *fixture) msg(chat string, daysAgo int) {
	f.t.Helper()
	msgN++
	f.exec(`INSERT INTO messages (id, chat_jid, sender, timestamp) VALUES (?, ?, 'x@s.whatsapp.net', ?)`,
		"m"+strconv.Itoa(msgN), chat, time.Now().Unix()-int64(daysAgo)*86400)
}

func (f *fixture) circle(name string, members ...string) int64 {
	f.t.Helper()
	c, err := f.st.CreateCircle(name, "#fff", "")
	if err != nil {
		f.t.Fatal(err)
	}
	for _, m := range members {
		typ := db.MemberContact
		if len(m) > 5 && m[len(m)-5:] == "@g.us" {
			typ = db.MemberGroup
		}
		if err := f.st.AddCircleMember(c.ID, typ, m); err != nil {
			f.t.Fatal(err)
		}
	}
	return c.ID
}

func find(unc []UncoveredChat, jid string) *UncoveredChat {
	for i := range unc {
		if unc[i].JID == jid {
			return &unc[i]
		}
	}
	return nil
}

func TestActivityPicksCircleWithMostSharedPeople(t *testing.T) {
	f := newFixture(t)
	// Circle A's group has 1, 2, 3. Circle B's group has 4.
	f.group("a@g.us", "Alpha team", 90, "1", "2", "3")
	f.group("b@g.us", "Beta team", 90, "4")
	a := f.circle("Alpha", "a@g.us")
	f.circle("Beta", "b@g.us")
	// A new, active group with 1, 2, 4 and a stranger: A has 2 people, B has 1.
	f.group("new@g.us", "Launch", 1, "1", "2", "4", "9")
	// A DM with person 3, who is in A's group but not a member contact. By
	// the circle model 3 is fully in A, so the DM is already covered.
	f.msg("3@s.whatsapp.net", 2)

	recs, unc, err := New(f.st).Recommend(ownPhone)
	if err != nil {
		t.Fatal(err)
	}
	g := find(unc, "new@g.us")
	if g == nil || g.CircleID != a || g.Shared != 2 {
		t.Fatalf("group suggestion = %+v, want circle %d with 2 shared", g, a)
	}
	if d := find(unc, "3@s.whatsapp.net"); d != nil {
		t.Fatalf("a DM of a person fully in a circle is covered, got %+v", d)
	}
	if len(recs) == 0 || recs[0].Kind != "activity" {
		t.Fatalf("activity recs must rank first: %+v", recs)
	}
	// Covered chats (a@g.us has old messages only; b@g.us too) are not listed.
	if find(unc, "a@g.us") != nil {
		t.Fatal("a chat in a circle must not be listed")
	}
}

func TestActivityPrefersTheMostSpecificCircle(t *testing.T) {
	f := newFixture(t)
	f.group("mofa@g.us", "MoFA core", 90, "1", "2")
	f.group("one@g.us", "Company", 90, "1", "2", "5")
	parent := f.circle("OneStudio", "one@g.us", "1@s.whatsapp.net", "2@s.whatsapp.net")
	child := f.circle("MoFA", "mofa@g.us")
	f.st.AddCircleMember(parent, db.MemberCircle, strconv.FormatInt(child, 10))
	f.group("new@g.us", "Sarde Support", 1, "1", "2")

	_, unc, err := New(f.st).Recommend(ownPhone)
	if err != nil {
		t.Fatal(err)
	}
	if g := find(unc, "new@g.us"); g == nil || g.CircleID != child {
		t.Fatalf("want the sub-circle MoFA, got %+v", g)
	}
}

func TestHiddenChatNeverSuggested(t *testing.T) {
	f := newFixture(t)
	f.group("a@g.us", "Alpha", 90, "1", "2")
	f.circle("Alpha", "a@g.us")
	f.group("h@g.us", "Hidden group", 1, "1", "2")
	f.st.HideChat("h@g.us")
	// A DM hidden under its @lid form, active under its phone form.
	f.exec(`INSERT INTO contacts (jid, lid, phone, name) VALUES ('7@s.whatsapp.net', '777', '7', 'Seven')`)
	f.exec(`INSERT INTO group_participants (group_jid, jid, phone) VALUES ('a@g.us', '777@lid', '7')`)
	f.st.HideChat("777@lid")
	f.msg("7@s.whatsapp.net", 1)
	f.msg("777@lid", 1)

	recs, unc, err := New(f.st).Recommend(ownPhone)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range []string{"h@g.us", "7@s.whatsapp.net", "777@lid"} {
		if find(unc, j) != nil {
			t.Fatalf("hidden chat %s listed", j)
		}
	}
	for _, r := range recs {
		for _, m := range r.Members {
			if m.Ref == "h@g.us" || m.Ref == "7@s.whatsapp.net" || m.Ref == "777@lid" {
				t.Fatalf("hidden chat in rec %s", r.ID)
			}
		}
	}
}

func TestStaleKeywordAndNameRecsDropped(t *testing.T) {
	f := newFixture(t)
	f.group("old1@g.us", "Website old", 90, "1", "2")
	f.group("old2@g.us", "Website older", 100, "1", "2")
	f.group("new1@g.us", "Nova one", 3, "3", "4")
	f.group("new2@g.us", "Nova two", 5, "3", "4")
	f.group("kwold@g.us", "Zeta stale", 90, "5")
	f.group("kwnew@g.us", "Zeta fresh", 2, "6")
	z := f.circle("Zeta")
	f.st.UpdateCircle(z, "Zeta", "#fff", "", []string{"zeta"})

	recs, _, err := New(f.st).Recommend(ownPhone)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]Recommendation{}
	for _, r := range recs {
		ids[r.ID] = r
	}
	if _, ok := ids["new:website"]; ok {
		t.Fatal("stale name rec kept")
	}
	if _, ok := ids["new:nova"]; !ok {
		t.Fatalf("fresh name rec missing: %v", ids)
	}
	kw, ok := ids["kw:"+strconv.FormatInt(z, 10)]
	if !ok {
		t.Fatal("keyword rec missing")
	}
	for _, m := range kw.Members {
		if m.Ref == "kwold@g.us" {
			t.Fatal("stale group in keyword rec")
		}
	}
}

func TestNameMatchesWholeWords(t *testing.T) {
	if nameMatches("onecommunity", []string{"ECO"}) {
		t.Fatal("ECO must not match inside a word")
	}
	if !nameMatches("ECO team", []string{"ECO"}) || !nameMatches("The Agentic Transformation group", []string{"Agentic Transformation"}) {
		t.Fatal("whole words must match")
	}
}

func TestFakePhoneDoesNotWin(t *testing.T) {
	f := newFixture(t)
	f.exec(`INSERT INTO contacts (jid, lid) VALUES ('555@s.whatsapp.net', '555')`) // fake
	f.exec(`INSERT INTO contacts (jid, lid) VALUES ('9665@s.whatsapp.net', '555')`) // real
	pp := New(f.st).loadPeople()
	if got := pp.key("555@lid"); got != "9665@s.whatsapp.net" {
		t.Fatalf("key = %s", got)
	}
}
