package api

import (
	"net/http"
	"strconv"
	"testing"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/reco"
)

// TestRecApplyToExistingCircle — "Add to circle…" puts a new-circle
// suggestion's members into an existing circle, does NOT bring the group's
// people in as contacts (new rule), and hides the suggestion.
func TestRecApplyToExistingCircle(t *testing.T) {
	s, st := tasksServer(t)
	mofa, _ := st.CreateCircle("MoFA", "#fff", "")
	st.DB.Exec(`INSERT INTO groups (jid, name) VALUES ('sarde@g.us', 'Sarde Support')`)
	st.DB.Exec(`INSERT INTO group_participants (group_jid, jid, phone) VALUES ('sarde@g.us', '5@s.whatsapp.net', '5')`)

	body := map[string]any{
		"id":        "new:sarde",
		"circle_id": mofa.ID,
		"members": []map[string]string{
			{"type": "group", "ref": "sarde@g.us", "label": "Sarde Support"},
			{"type": "contact", "ref": "9@s.whatsapp.net", "label": "Amer"},
		},
	}
	var out struct {
		Added int `json:"added"`
	}
	if code := call(t, s.handleRecApply, "POST", "/api/v2/circles/recommendations/apply", body, &out); code != 200 {
		t.Fatalf("apply: %d", code)
	}
	if out.Added != 2 {
		t.Fatalf("added = %d", out.Added)
	}
	got := map[string]bool{}
	ms, _ := st.GetCircleMembers(mofa.ID)
	for _, m := range ms {
		got[m.MemberType+":"+m.MemberRef] = true
	}
	for _, w := range []string{"group:sarde@g.us", "contact:9@s.whatsapp.net"} {
		if !got[w] {
			t.Fatalf("missing %s in %v", w, got)
		}
	}
	if got["contact:5@s.whatsapp.net"] {
		t.Fatal("a group's people must not be added as contacts any more")
	}
	if !s.loadDismissedRecs()["new:sarde"] {
		t.Fatal("the suggestion must be hidden after apply")
	}

	// An activity suggestion is not hidden: it goes away by itself.
	body["id"] = "act:x@g.us"
	call(t, s.handleRecApply, "POST", "/api/v2/circles/recommendations/apply", body, nil)
	if s.loadDismissedRecs()["act:x@g.us"] {
		t.Fatal("activity suggestion must not be dismissed")
	}

	// Merge preview and merge through the API.
	other, _ := st.CreateCircle("Sarde", "#000", "")
	st.AddCircleMember(other.ID, db.MemberGroup, "g2@g.us")
	var pre db.MergeResult
	if code := call(t, s.handleCircleByID, "GET", "/api/v2/circles/"+strconv.FormatInt(other.ID, 10)+"/merge?into="+strconv.FormatInt(mofa.ID, 10), nil, &pre); code != 200 || !pre.DryRun || pre.Members != 1 {
		t.Fatalf("preview %d %+v", code, pre)
	}
	if code := call(t, s.handleCircleByID, "POST", "/api/v2/circles/"+strconv.FormatInt(other.ID, 10)+"/merge", map[string]int64{"into": mofa.ID}, nil); code != 200 {
		t.Fatalf("merge: %d", code)
	}
	if c, _ := st.GetCircle(other.ID); c != nil {
		t.Fatal("source circle still there")
	}
}

// TestCircleMembersHideHiddenChats — while locked, GET /circles/{id} and
// GET /groups leave out hidden groups and people. Unlocked shows them.
func TestCircleMembersHideHiddenChats(t *testing.T) {
	s, st := tasksServer(t)
	c, _ := st.CreateCircle("BIV", "#fff", "")
	st.DB.Exec(`INSERT INTO groups (jid, name) VALUES ('secret@g.us', 'Secret Group'), ('open@g.us', 'Open Group')`)
	st.AddCircleMember(c.ID, db.MemberGroup, "secret@g.us")
	st.AddCircleMember(c.ID, db.MemberGroup, "open@g.us")
	st.AddCircleMember(c.ID, db.MemberContact, "7@s.whatsapp.net")
	st.AddCircleMember(c.ID, db.MemberContact, "8@s.whatsapp.net")
	st.DB.Exec(`INSERT INTO hidden_chats (chat_jid, added_at) VALUES ('secret@g.us', 1), ('7@s.whatsapp.net', 1)`)

	var out struct {
		Members []db.CircleMember `json:"members"`
	}
	h := func(w http.ResponseWriter, r *http.Request) { s.handleCircleEntity(w, r, c.ID) }
	if code := call(t, h, "GET", "/api/v2/circles/"+strconv.FormatInt(c.ID, 10), nil, &out); code != 200 {
		t.Fatalf("get: %d", code)
	}
	got := map[string]bool{}
	for _, m := range out.Members {
		got[m.MemberRef] = true
	}
	if got["secret@g.us"] || got["7@s.whatsapp.net"] {
		t.Fatalf("hidden members shown while locked: %v", got)
	}
	if !got["open@g.us"] || !got["8@s.whatsapp.net"] {
		t.Fatalf("normal members missing: %v", got)
	}

	var groups []db.Group
	call(t, s.handleGroups, "GET", "/api/v2/groups", nil, &groups)
	for _, g := range groups {
		if g.JID == "secret@g.us" {
			t.Fatal("hidden group listed while locked")
		}
	}
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
}

// TestRecSkipOneItem: rejecting one item hides only that item, for that
// circle, and restore brings it back.
func TestRecSkipOneItem(t *testing.T) {
	s, _ := tasksServer(t)
	var out struct {
		Key string `json:"key"`
	}
	body := map[string]any{"id": "groups:7", "circle_id": 7, "ref": "a@g.us"}
	if code := call(t, s.handleRecSkip, "POST", "/api/v2/circles/recommendations/skip", body, &out); code != 200 {
		t.Fatalf("skip: %d", code)
	}
	rec := reco.Recommendation{ID: "kw:7", CircleID: 7, Members: []reco.RecMember{
		{Type: "group", Ref: "a@g.us"}, {Type: "group", Ref: "b@g.us"},
	}}
	got := dropSkipped(rec, s.loadDismissedRecs())
	if len(got) != 1 || got[0].Ref != "b@g.us" {
		t.Fatalf("want only b@g.us (skip is per circle, any kind), got %v", got)
	}
	other := reco.Recommendation{ID: "groups:8", CircleID: 8, Members: rec.Members}
	if n := len(dropSkipped(other, s.loadDismissedRecs())); n != 2 {
		t.Fatalf("another circle must keep both, got %d", n)
	}
	call(t, s.handleRecRestore, "POST", "/api/v2/circles/recommendations/restore", map[string]any{"id": out.Key}, nil)
	if n := len(dropSkipped(rec, s.loadDismissedRecs())); n != 2 {
		t.Fatalf("restore must bring it back, got %d", n)
	}
}
