package api

import (
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

// TestMaybeDoneAPI — list, detail and counts carry the mark; confirm closes
// the task with the proof as its completion; dismiss removes the mark.
func TestMaybeDoneAPI(t *testing.T) {
	s, st := tasksServer(t)
	group := "120363000000000003@g.us"
	st.StoreMessage(&db.Message{ID: "P1", ChatJID: group, Sender: tSami, Content: "خلصت", Timestamp: 1000})
	a, _ := st.CreateTask(&db.Task{Title: "a", Kind: db.KindOnMe, OriginChatJID: group, OriginMessageID: "m1"})
	b, _ := st.CreateTask(&db.Task{Title: "b", Kind: db.KindOnMe, OriginChatJID: group, OriginMessageID: "m2"})
	st.AddMaybeDone(a.ID, group, "P1", 0.6, "خلصت")
	st.AddMaybeDone(b.ID, group, "P1", 0.7, "خلصت")

	var list []db.Task
	call(t, s.handleTasks, "GET", "/api/v2/tasks", nil, &list)
	marks := 0
	for _, tk := range list {
		if tk.MaybeDone != nil {
			marks++
			if tk.MaybeDone.MessageID != "P1" || tk.MaybeDone.TS != 1000 || tk.MaybeDone.SenderName != "Sami" {
				t.Errorf("mark details: %+v", tk.MaybeDone)
			}
		}
	}
	if marks != 2 {
		t.Fatalf("want 2 marks in the list, got %d", marks)
	}
	var c db.TaskCounts
	call(t, s.handleTaskCounts, "GET", "/api/v2/tasks/counts", nil, &c)
	if c.MaybeDone != 2 {
		t.Errorf("counts maybe_done = %d, want 2", c.MaybeDone)
	}

	var got db.Task
	if code := call(t, s.handleTaskByID, "POST", "/api/v2/tasks/1/maybe-done", map[string]string{"action": "confirm"}, &got); code != 200 {
		t.Fatalf("confirm: %d", code)
	}
	if got.Status != db.TaskDone || got.MaybeDone != nil {
		t.Errorf("after confirm: status %q, mark %+v", got.Status, got.MaybeDone)
	}
	if code := call(t, s.handleTaskByID, "POST", "/api/v2/tasks/2/maybe-done", map[string]string{"action": "dismiss"}, &got); code != 200 {
		t.Fatalf("dismiss: %d", code)
	}
	if got.Status == db.TaskDone || got.MaybeDone != nil {
		t.Errorf("after dismiss: status %q, mark %+v", got.Status, got.MaybeDone)
	}
	if code := call(t, s.handleTaskByID, "POST", "/api/v2/tasks/2/maybe-done", map[string]string{"action": "dismiss"}, nil); code != 409 {
		t.Errorf("a second dismiss: %d, want 409", code)
	}
	if code := call(t, s.handleTaskByID, "POST", "/api/v2/tasks/2/maybe-done", map[string]string{"action": "x"}, nil); code != 400 {
		t.Errorf("bad action: %d, want 400", code)
	}
	call(t, s.handleTaskCounts, "GET", "/api/v2/tasks/counts", nil, &c)
	if c.MaybeDone != 0 {
		t.Errorf("counts after settling = %d, want 0", c.MaybeDone)
	}
}

// TestMaybeDoneHiddenChatNeverShows — a task whose proof is in a hidden chat
// is left out of a locked list and counts, like a linked message.
func TestMaybeDoneHiddenChatNeverShows(t *testing.T) {
	s, st := tasksServer(t)
	group := "120363000000000004@g.us"
	tk, _ := st.CreateTask(&db.Task{Title: "g", Kind: db.KindOnMe, OriginChatJID: group, OriginMessageID: "m1"})
	st.AddMaybeDone(tk.ID, tSami, "S1", 0.6, "done")
	if err := st.HideChat(tSamiL); err != nil {
		t.Fatal(err)
	}
	var list []db.Task
	call(t, s.handleTasks, "GET", "/api/v2/tasks", nil, &list)
	for _, x := range list {
		if x.ID == tk.ID || x.MaybeDone != nil {
			t.Errorf("a hidden chat's proof leaked: %+v", x)
		}
	}
	var c db.TaskCounts
	call(t, s.handleTaskCounts, "GET", "/api/v2/tasks/counts", nil, &c)
	if c.MaybeDone != 0 {
		t.Errorf("counts maybe_done = %d, want 0", c.MaybeDone)
	}
	var detail struct {
		Task db.Task `json:"task"`
	}
	call(t, s.handleTaskByID, "GET", "/api/v2/tasks/1", nil, &detail)
	if detail.Task.MaybeDone != nil {
		t.Errorf("detail leaked the hidden proof: %+v", detail.Task.MaybeDone)
	}
	if code := call(t, s.handleTaskByID, "POST", "/api/v2/tasks/1/maybe-done", map[string]string{"action": "confirm"}, nil); code != 404 {
		t.Errorf("confirm on a hidden task: %d, want 404", code)
	}
}
