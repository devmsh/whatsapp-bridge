package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

const (
	tMe    = "966500000001@s.whatsapp.net"
	tSami  = "966500000002@s.whatsapp.net"
	tSamiL = "222222@lid"
)

func tasksServer(t *testing.T) (*Server, *db.Store) {
	t.Helper()
	st, err := db.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	st.PutSyncState(db.OwnJIDKey, tMe)
	st.StoreContact(&db.Contact{JID: tMe, LID: "111111", Phone: "966500000001", Name: "Me"})
	st.StoreContact(&db.Contact{JID: tSami, LID: "222222", Phone: "966500000002", Name: "Sami"})
	return &Server{store: st, hiddenUnlocker: newHiddenUnlocker()}, st
}

func call(t *testing.T, h http.HandlerFunc, method, url string, body interface{}, out interface{}) int {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(method, url, &buf))
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: decode %q: %v", method, url, rec.Body.String(), err)
		}
	}
	return rec.Code
}

// TestManualTaskCreatorAndKind — a manual task is made by me; its kind
// follows the assignee, also when the assignee changes later.
func TestManualTaskCreatorAndKind(t *testing.T) {
	s, _ := tasksServer(t)
	var mine, theirs db.Task
	call(t, s.handleTasks, "POST", "/api/v2/tasks", map[string]string{"title": "mine"}, &mine)
	call(t, s.handleTasks, "POST", "/api/v2/tasks",
		map[string]string{"title": "theirs", "assignee_jid": tSami}, &theirs)
	if mine.CreatorJID != tMe || mine.Kind != db.KindOnMe {
		t.Errorf("mine: creator %q kind %q", mine.CreatorJID, mine.Kind)
	}
	if theirs.Kind != db.KindAskedByMe || theirs.OwnerName != "Sami" || theirs.RequesterName != "Me" {
		t.Errorf("theirs: kind %q owner %q requester %q", theirs.Kind, theirs.OwnerName, theirs.RequesterName)
	}
	if theirs.Items == nil {
		t.Errorf("items must be [] not null")
	}
	var upd db.Task
	call(t, s.handleTaskByID, "PUT", "/api/v2/tasks/"+idStr(theirs.ID),
		map[string]string{"assignee_jid": "111111@lid"}, &upd)
	if upd.Kind != db.KindOnMe {
		t.Errorf("assignee changed to me (LID): kind %q", upd.Kind)
	}
}

// TestActingAcceptsAndUndo — a PUT accepts a pending task; review can go
// back to pending_review (undo of "Not a task").
func TestActingAcceptsAndUndo(t *testing.T) {
	s, st := tasksServer(t)
	tk, _ := st.CreateTask(&db.Task{Title: "x", ReviewStatus: db.ReviewPending, Kind: db.KindTeamClient,
		AssigneeJID: tSami})
	var upd db.Task
	call(t, s.handleTaskByID, "PUT", "/api/v2/tasks/"+idStr(tk.ID), map[string]string{"status": "done"}, &upd)
	if upd.ReviewStatus != db.ReviewAccepted || upd.Status != db.TaskDone {
		t.Errorf("after done: review %q status %q", upd.ReviewStatus, upd.Status)
	}
	call(t, s.handleTaskByID, "PUT", "/api/v2/tasks/"+idStr(tk.ID), map[string]string{"assignee_jid": tMe}, &upd)
	if upd.Kind != db.KindTeamClient {
		t.Errorf("team_client must stay team_client, got %q", upd.Kind)
	}
	call(t, s.handleTaskByID, "POST", "/api/v2/tasks/"+idStr(tk.ID)+"/review",
		map[string]string{"review_status": "rejected"}, &upd)
	call(t, s.handleTaskByID, "POST", "/api/v2/tasks/"+idStr(tk.ID)+"/review",
		map[string]string{"review_status": "pending_review"}, &upd)
	if upd.ReviewStatus != db.ReviewPending {
		t.Errorf("undo: review %q", upd.ReviewStatus)
	}
}

// TestTaskListFiltersAndCounts — ?kind=, ?chat= (origin and linked, DM twin)
// and the counts endpoint.
func TestTaskListFiltersAndCounts(t *testing.T) {
	s, st := tasksServer(t)
	a, _ := st.CreateTask(&db.Task{Title: "a", Kind: db.KindOnMe, OriginChatJID: tSami, OriginMessageID: "m1"})
	b, _ := st.CreateTask(&db.Task{Title: "b", Kind: db.KindAskedByMe, OriginChatJID: "120363000000000002@g.us",
		OriginMessageID: "m2"})
	st.LinkTaskMessage(b.ID, tSamiL, "m3", "evidence")
	st.CreateTask(&db.Task{Title: "c", Kind: db.KindAskedByMe, OriginChatJID: "120363000000000003@g.us"})

	var got []db.Task
	call(t, s.handleTasks, "GET", "/api/v2/tasks?kind=on_me", nil, &got)
	if len(got) != 1 || got[0].ID != a.ID {
		t.Errorf("kind=on_me: %d tasks", len(got))
	}
	call(t, s.handleTasks, "GET", "/api/v2/tasks?chat="+tSamiL, nil, &got)
	if len(got) != 2 {
		t.Errorf("chat=LID form: want a (origin, phone form) and b (linked), got %d", len(got))
	}
	call(t, s.handleTasks, "GET", "/api/v2/tasks?chat="+tSami+"&kind=asked_by_me", nil, &got)
	if len(got) != 1 || got[0].ID != b.ID {
		t.Errorf("chat+kind: %d tasks", len(got))
	}

	var c db.TaskCounts
	call(t, s.handleTaskCounts, "GET", "/api/v2/tasks/counts", nil, &c)
	if c.OnMe != 1 || c.AskedByMe != 2 {
		t.Errorf("counts: %+v", c)
	}
	call(t, s.handleTaskCounts, "GET", "/api/v2/tasks/counts?chat="+tSami, nil, &c)
	if c.OnMe != 1 || c.AskedByMe != 1 {
		t.Errorf("chat counts: %+v", c)
	}

	var me map[string]string
	call(t, s.handleMe, "GET", "/api/v2/me", nil, &me)
	if me["own_jid"] != tMe || me["own_lid"] != "111111@lid" {
		t.Errorf("me: %v", me)
	}
}

func idStr(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// TestHiddenChatsNeverLeak — when locked, a hidden chat (any DM form) gives
// no tasks and zero counts, and a task linked to a hidden chat is left out
// of other lists and counts.
func TestHiddenChatsNeverLeak(t *testing.T) {
	s, st := tasksServer(t)
	group := "120363000000000002@g.us"
	inDM, _ := st.CreateTask(&db.Task{Title: "dm", Kind: db.KindOnMe, OriginChatJID: tSami, OriginMessageID: "m1"})
	linked, _ := st.CreateTask(&db.Task{Title: "linked", Kind: db.KindOnMe, OriginChatJID: group, OriginMessageID: "m2"})
	st.LinkTaskMessage(linked.ID, tSamiL, "m3", "evidence")
	plain, _ := st.CreateTask(&db.Task{Title: "plain", Kind: db.KindOnMe, OriginChatJID: group, OriginMessageID: "m4"})
	// Hidden in the LID form only; the tasks use the phone form or the LID.
	if err := st.HideChat(tSamiL); err != nil {
		t.Fatal(err)
	}

	var got []db.Task
	for _, form := range []string{tSami, tSamiL} {
		call(t, s.handleTasks, "GET", "/api/v2/tasks?chat="+form, nil, &got)
		if len(got) != 0 {
			t.Errorf("chat=%s: hidden chat leaked %d tasks", form, len(got))
		}
		var c db.TaskCounts
		call(t, s.handleTaskCounts, "GET", "/api/v2/tasks/counts?chat="+form, nil, &c)
		if c != (db.TaskCounts{}) {
			t.Errorf("chat=%s: hidden chat counts %+v", form, c)
		}
	}
	call(t, s.handleTasks, "GET", "/api/v2/tasks?chat="+group, nil, &got)
	if len(got) != 1 || got[0].ID != plain.ID {
		t.Errorf("group list must hold only the plain task, got %d", len(got))
	}
	call(t, s.handleTasks, "GET", "/api/v2/tasks", nil, &got)
	if len(got) != 1 || got[0].ID != plain.ID {
		t.Errorf("full list must hold only the plain task, got %d", len(got))
	}
	var c db.TaskCounts
	call(t, s.handleTaskCounts, "GET", "/api/v2/tasks/counts", nil, &c)
	if c.OnMe != 1 {
		t.Errorf("counts must leave out hidden tasks: %+v", c)
	}

	// Unlocked: only the task made in the hidden chat.
	tok := s.hiddenUnlocker.Mint()
	call(t, s.handleTasks, "GET", "/api/v2/tasks?unlock="+tok, nil, &got)
	if len(got) != 1 || got[0].ID != inDM.ID {
		t.Errorf("unlocked list: want the hidden DM task, got %d", len(got))
	}
}
