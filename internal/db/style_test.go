package db_test

import (
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

func strp(s string) *string { return &s }
func boolp(b bool) *bool    { return &b }

// TestChatStyle: a chat with no row reads as empty; a patch changes only
// the fields it names; the AI question time is kept.
func TestChatStyle(t *testing.T) {
	st := newTestStore(t)
	jid := "sara@s.whatsapp.net"

	p, err := st.GetChatStyle(jid)
	if err != nil || p.ChatJID != jid || p.Gender != "" || p.AutoReply {
		t.Fatalf("empty: %+v %v", p, err)
	}
	p, err = st.UpdateChatStyle(jid, db.StylePersonPatch{Gender: strp("female"), Nickname: strp(" سوسو ")})
	if err != nil || p.Gender != "female" || p.Nickname != "سوسو" || p.UpdatedAt == 0 {
		t.Fatalf("patch 1: %+v %v", p, err)
	}
	if err := st.SetAIQuestionAt(jid, 1234); err != nil {
		t.Fatal(err)
	}
	p, _ = st.UpdateChatStyle(jid, db.StylePersonPatch{AutoReply: boolp(true)})
	if p.Gender != "female" || p.Nickname != "سوسو" || !p.AutoReply || p.AIQuestionAt != 1234 {
		t.Fatalf("patch 2 must keep the other fields: %+v", p)
	}
	jids, _ := st.AutoReplyChatJIDs()
	if len(jids) != 1 || jids[0] != jid {
		t.Fatalf("auto chats: %v", jids)
	}
}

// TestStyleCorrections: global and chat corrections, the draft list holds
// both, delete works.
func TestStyleCorrections(t *testing.T) {
	st := newTestStore(t)
	g, _ := st.AddStyleCorrection("", "never use full stops")
	c, _ := st.AddStyleCorrection("a@s.whatsapp.net", "call him يا هندسه")
	st.AddStyleCorrection("b@s.whatsapp.net", "other chat")

	all, _ := st.ListStyleCorrections()
	if len(all) != 3 {
		t.Fatalf("all: %d", len(all))
	}
	mine, _ := st.ListChatCorrections("a@s.whatsapp.net")
	if len(mine) != 1 || mine[0].ID != c.ID {
		t.Fatalf("chat: %+v", mine)
	}
	draft, _ := st.CorrectionsForDraft("a@s.whatsapp.net")
	if len(draft) != 2 || draft[0].ID != g.ID || draft[1].ID != c.ID {
		t.Fatalf("draft list must be global + this chat, oldest first: %+v", draft)
	}
	st.DeleteStyleCorrection(g.ID)
	all, _ = st.ListStyleCorrections()
	if len(all) != 2 {
		t.Fatalf("after delete: %d", len(all))
	}
	empty, _ := st.ListChatCorrections("none")
	if empty == nil {
		t.Fatal("nil slice")
	}
}

// TestStyleGlobals: about text and the auto switch (off by default).
func TestStyleGlobals(t *testing.T) {
	st := newTestStore(t)
	if st.AutoReplyEnabled() {
		t.Fatal("auto reply must be off by default")
	}
	st.SetAutoReplyEnabled(true)
	st.SetStyleAbout("  I write short  ")
	if !st.AutoReplyEnabled() || st.StyleAbout() != "I write short" {
		t.Fatalf("globals: %v %q", st.AutoReplyEnabled(), st.StyleAbout())
	}
}

// TestAutoReplies: one row per trigger message, list and seen.
func TestAutoReplies(t *testing.T) {
	st := newTestStore(t)
	a := db.AutoReply{ChatJID: "a@s.whatsapp.net", TriggerMsgID: "M1", Status: db.AutoReplySent, Text: "تمام"}
	id, ins, err := st.InsertAutoReply(a)
	if err != nil || !ins || id == 0 {
		t.Fatalf("insert: %d %v %v", id, ins, err)
	}
	id2, ins2, _ := st.InsertAutoReply(a)
	if ins2 || id2 != id {
		t.Fatalf("second insert must be ignored: %d %v", id2, ins2)
	}
	st.InsertAutoReply(db.AutoReply{ChatJID: "a@s.whatsapp.net", TriggerMsgID: "M2", Status: db.AutoReplyLeft,
		Reason: "asks for money", Options: []string{"no", "later"}})
	if !st.HasAutoReply("a@s.whatsapp.net", "M1") || st.HasAutoReply("a@s.whatsapp.net", "M9") {
		t.Fatal("HasAutoReply")
	}
	list, _ := st.ListAutoReplies(true, 0)
	if len(list) != 2 || st.CountUnseenAutoReplies() != 2 {
		t.Fatalf("list: %d", len(list))
	}
	if list[0].Options == nil || list[1].Options == nil {
		t.Fatal("options must never be nil")
	}
	st.MarkAutoReplySeen(id)
	if st.CountUnseenAutoReplies() != 1 {
		t.Fatal("seen one")
	}
	st.MarkAllAutoRepliesSeen()
	if n, _ := st.ListAutoReplies(true, 0); len(n) != 0 {
		t.Fatal("seen all")
	}
	if all, _ := st.ListAutoReplies(false, 0); len(all) != 2 || !all[0].Seen {
		t.Fatal("full list keeps seen rows")
	}
}
