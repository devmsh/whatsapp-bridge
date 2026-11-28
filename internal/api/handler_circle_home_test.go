package api

import (
	"fmt"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
)

// TestCircleHome checks the home API shape, the sub-circle roll-up, and that
// a hidden chat never shows while locked. It also checks the Tasks list
// ?circle= filter uses the same roll-up.
func TestCircleHome(t *testing.T) {
	s, st := tasksServer(t)
	now := time.Now().Unix()
	parent, _ := st.CreateCircle("BIV", "#111", "")
	child, _ := st.CreateCircle("ZOD", "#222", "")
	st.AddCircleMember(parent.ID, db.MemberCircle, fmt.Sprint(child.ID))

	st.DB.Exec(`INSERT INTO groups (jid, name) VALUES ('zod@g.us', 'ZOD team'), ('priv@g.us', 'Private')`)
	st.StoreChat(&db.Chat{JID: "zod@g.us", Name: "ZOD team", LastMessageAt: now - 3600})
	st.StoreChat(&db.Chat{JID: "priv@g.us", Name: "Private", LastMessageAt: now - 3600})
	st.StoreChat(&db.Chat{JID: tSami, Name: "Sami", LastMessageAt: now - 600})
	st.AddCircleMember(child.ID, db.MemberGroup, "zod@g.us")
	st.AddCircleMember(child.ID, db.MemberGroup, "priv@g.us")
	st.DB.Exec(`INSERT INTO group_participants (group_jid, jid, phone) VALUES ('zod@g.us', '222222@lid', '966500000002')`)
	st.HideChat("priv@g.us")
	// Sami wrote last: the DM waits for my reply.
	st.DB.Exec(`INSERT INTO messages (id, chat_jid, sender, content, timestamp, is_from_me) VALUES ('m1', ?, ?, 'hi?', ?, 0)`,
		tSami, tSami, now-600)

	overdue, _ := st.CreateTask(&db.Task{Title: "overdue in ZOD", DueAt: now - 86400, OriginChatJID: "zod@g.us", Kind: db.KindOnMe})
	db.SetTaskCircleLinks(st.DB, overdue.ID, []db.TaskCircleLink{{CircleID: child.ID, Source: db.LinkChat}})
	secret, _ := st.CreateTask(&db.Task{Title: "secret", OriginChatJID: "priv@g.us", Kind: db.KindAskedByMe})
	db.SetTaskCircleLinks(st.DB, secret.ID, []db.TaskCircleLink{{CircleID: child.ID, Source: db.LinkChat}})
	rej, _ := st.CreateTask(&db.Task{Title: "rejected", OriginChatJID: "zod@g.us", ReviewStatus: db.ReviewRejected})
	db.SetTaskCircleLinks(st.DB, rej.ID, []db.TaskCircleLink{{CircleID: child.ID, Source: db.LinkChat}})

	var h db.CircleHome
	url := fmt.Sprintf("/api/v2/circles/%d/home", parent.ID)
	if code := call(t, s.handleCircleByID, "GET", url, nil, &h); code != 200 {
		t.Fatalf("home: %d", code)
	}
	if h.Circle == nil || h.Circle.ID != parent.ID || !h.Subs {
		t.Fatalf("circle %+v subs %v", h.Circle, h.Subs)
	}
	if len(h.Breadcrumb) != 1 || len(h.Children) != 1 || h.Children[0].ID != child.ID {
		t.Fatalf("breadcrumb %+v children %+v", h.Breadcrumb, h.Children)
	}
	if h.Children[0].Counts.OpenTasks.Total != 1 {
		t.Fatalf("child counts %+v", h.Children[0].Counts)
	}
	// Roll-up: the ZOD task shows on BIV. The hidden chat's task and the
	// rejected task do not.
	if h.Counts.OpenTasks.Total != 1 || len(h.Tasks) != 1 || h.Tasks[0].ID != overdue.ID {
		t.Fatalf("tasks %+v counts %+v", h.Tasks, h.Counts)
	}
	for _, c := range append(h.Chats.Active, h.Chats.Quiet...) {
		if c.JID == "priv@g.us" {
			t.Fatal("hidden chat shown while locked")
		}
	}
	if len(h.Chats.Active) != 2 { // the ZOD group and Sami's DM (fully in ZOD)
		t.Fatalf("active chats %+v", h.Chats.Active)
	}
	if len(h.People.FullyIn) != 1 || h.People.FullyIn[0].JID != tSami || h.People.FullyIn[0].CircleID != child.ID {
		t.Fatalf("people %+v", h.People)
	}
	kinds := map[string]bool{}
	for _, n := range h.NeedsYou {
		kinds[n.Kind] = true
	}
	if !kinds["overdue"] || !kinds["awaiting_reply"] || h.NeedsYou[0].Kind != "overdue" {
		t.Fatalf("needs you %+v", h.NeedsYou)
	}
	if h.Stale {
		t.Fatal("an active circle is not stale")
	}

	// subs=0: the parent alone has nothing.
	var alone db.CircleHome
	call(t, s.handleCircleByID, "GET", url+"?subs=0", nil, &alone)
	if alone.Counts.OpenTasks.Total != 0 || len(alone.Chats.Active) != 0 || !alone.Stale {
		t.Fatalf("subs=0 %+v", alone.Counts)
	}

	// The Tasks list filter uses the same roll-up.
	var list []db.Task
	call(t, s.handleTasks, "GET", fmt.Sprintf("/api/v2/tasks?circle=%d", parent.ID), nil, &list)
	ids := map[int64]bool{}
	for _, tk := range list {
		ids[tk.ID] = true
	}
	if !ids[overdue.ID] || ids[secret.ID] {
		t.Fatalf("tasks ?circle= %v", ids)
	}
	call(t, s.handleTasks, "GET", fmt.Sprintf("/api/v2/tasks?circle=%d&subs=0", parent.ID), nil, &list)
	if len(list) != 0 {
		t.Fatalf("subs=0 list %d", len(list))
	}

	if code := call(t, s.handleCircleByID, "GET", "/api/v2/circles/9999/home", nil, nil); code != 404 {
		t.Fatalf("missing circle: %d", code)
	}
}

// TestManualTaskTakesChatCircle: a manual task made in a circle group chat
// gets that circle by the sure rule (no model call); a circle_id is a pin.
func TestManualTaskTakesChatCircle(t *testing.T) {
	s, st := tasksServer(t)
	c, _ := st.CreateCircle("MoFA", "", "")
	st.AddCircleMember(c.ID, db.MemberGroup, "m@g.us")
	var tk db.Task
	call(t, s.handleTasks, "POST", "/api/v2/tasks", map[string]any{"title": "x", "origin_chat_jid": "m@g.us"}, &tk)
	if len(tk.CircleLinks) != 1 || tk.CircleLinks[0].Source != db.LinkChat {
		t.Fatalf("links %+v", tk.CircleLinks)
	}
	call(t, s.handleTasks, "POST", "/api/v2/tasks", map[string]any{"title": "y", "circle_id": c.ID}, &tk)
	if len(tk.CircleLinks) != 1 || tk.CircleLinks[0].Source != db.LinkManual {
		t.Fatalf("links %+v", tk.CircleLinks)
	}
}
