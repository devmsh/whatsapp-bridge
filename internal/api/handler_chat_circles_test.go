package api

import (
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
)

// TestChatCirclesInfo checks the chat circle chip data: a group's circles,
// a DM fully in one circle, a shared DM, and the chat map without hidden chats.
func TestChatCirclesInfo(t *testing.T) {
	s, st := tasksServer(t)
	now := time.Now().Unix()
	biv, _ := st.CreateCircle("BIV", "#111", "")
	zod, _ := st.CreateCircle("ZOD", "#222", "")
	const tOmar = "966500000003@s.whatsapp.net"
	st.StoreContact(&db.Contact{JID: tOmar, LID: "333333", Phone: "966500000003", Name: "Omar"})

	st.DB.Exec(`INSERT INTO groups (jid, name) VALUES ('biv@g.us', 'BIV'), ('zod@g.us', 'ZOD'), ('priv@g.us', 'Private')`)
	for _, j := range []string{"biv@g.us", "zod@g.us", "priv@g.us", tSami, tOmar} {
		st.StoreChat(&db.Chat{JID: j, Name: j, LastMessageAt: now})
	}
	st.AddCircleMember(biv.ID, db.MemberGroup, "biv@g.us")
	st.AddCircleMember(zod.ID, db.MemberGroup, "zod@g.us")
	st.AddCircleMember(zod.ID, db.MemberGroup, "priv@g.us")
	// Sami is in both groups (shared). Omar only in ZOD (fully in).
	st.DB.Exec(`INSERT INTO group_participants (group_jid, jid, phone) VALUES
		('biv@g.us', '222222@lid', '966500000002'),
		('zod@g.us', '222222@lid', '966500000002'),
		('zod@g.us', '333333@lid', '966500000003')`)
	st.HideChat("priv@g.us")

	get := func(jid string) db.ChatCircles {
		var got db.ChatCircles
		if code := call(t, s.handleChatByJID, "GET", "/api/v2/chats/"+jid+"/circles-info", nil, &got); code != 200 {
			t.Fatalf("%s: %d", jid, code)
		}
		return got
	}
	if g := get("biv@g.us"); g.Kind != "group" || g.Shared || len(g.CircleIDs) != 1 || g.CircleIDs[0] != biv.ID {
		t.Fatalf("group: %+v", g)
	}
	if o := get(tOmar); o.Kind != "dm" || o.Shared || len(o.CircleIDs) != 1 || o.CircleIDs[0] != zod.ID {
		t.Fatalf("fully in: %+v", o)
	}
	// Shared: both circles, sorted by name (BIV before ZOD).
	if sm := get(tSami); !sm.Shared || len(sm.CircleIDs) != 2 || sm.CircleIDs[0] != biv.ID {
		t.Fatalf("shared: %+v", sm)
	}
	// A hidden chat is locked.
	if code := call(t, s.handleChatByJID, "GET", "/api/v2/chats/priv@g.us/circles-info", nil, nil); code != 403 {
		t.Fatalf("hidden chat: %d", code)
	}

	var cm struct {
		Chats map[string]db.ChatCircles `json:"chats"`
	}
	if code := call(t, s.handleCircleChatMap, "GET", "/api/v2/circles/chat-map", nil, &cm); code != 200 {
		t.Fatalf("map: %d", code)
	}
	if _, ok := cm.Chats["priv@g.us"]; ok {
		t.Fatal("hidden chat in the map")
	}
	if cm.Chats["zod@g.us"].Kind != "group" || !cm.Chats[tSami].Shared || cm.Chats[tOmar].CircleIDs[0] != zod.ID {
		t.Fatalf("map: %+v", cm.Chats)
	}
}
