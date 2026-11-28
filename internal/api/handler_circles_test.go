package api

import (
	"strconv"
	"testing"

	"whatsapp-bridge-v2/internal/db"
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
