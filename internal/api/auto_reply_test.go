package api

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/style"
)

// okInput is an input where every gate is open and nothing is drafted yet.
func okInput() autoInput {
	return autoInput{GlobalOn: true, ChatOn: true}
}

func TestAutoDecideGates(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*autoInput)
		want autoAction
		why  string
	}{
		{"all open -> draft", func(in *autoInput) {}, autoDraft, ""},
		{"global off", func(in *autoInput) { in.GlobalOn = false }, autoSkip, "off"},
		{"chat off", func(in *autoInput) { in.ChatOn = false }, autoSkip, "off"},
		{"excluded", func(in *autoInput) { in.ExcludedAI = true }, autoSkip, "AI"},
		{"ai question", func(in *autoInput) { in.AIQuestionAt = 5 }, autoSkip, "AI"},
		{"stale", func(in *autoInput) { in.StaleTrigger = true }, autoSkip, "old"},
		{"I answered", func(in *autoInput) { in.MineAfter = true }, autoSkip, "answered"},
		{"already logged", func(in *autoInput) { in.AlreadyLogged = true }, autoSkip, "already"},
		{"chat rate", func(in *autoInput) { in.ChatSentHour = autoMaxPerChatHour }, autoLeft, "rate limit"},
		{"total rate", func(in *autoInput) { in.TotalSentHour = autoMaxTotalHour }, autoLeft, "rate limit"},
		{"under rate", func(in *autoInput) { in.ChatSentHour = autoMaxPerChatHour - 1; in.TotalSentHour = autoMaxTotalHour - 1 }, autoDraft, ""},
		// I answered wins over the rate limit: no log row when I answered.
		{"answered beats rate", func(in *autoInput) { in.MineAfter = true; in.ChatSentHour = 99 }, autoSkip, ""},
	}
	for _, c := range cases {
		in := okInput()
		c.mod(&in)
		got := decideAuto(in)
		if got.Action != c.want {
			t.Errorf("%s: action = %v, want %v (%+v)", c.name, got.Action, c.want, got)
		}
		if c.why != "" && !strings.Contains(got.Reason, c.why) {
			t.Errorf("%s: reason %q does not have %q", c.name, got.Reason, c.why)
		}
	}
}

func TestAutoDecideAfterDraft(t *testing.T) {
	// needs_you -> left with the options
	in := okInput()
	in.Draft = &DraftResult{NeedsYou: &NeedsYou{ReasonCode: "decision", Reason: "asks for a meeting time", Options: []string{"a", "b"}}}
	got := decideAuto(in)
	if got.Action != autoLeft || got.Reason != "asks for a meeting time" || len(got.Options) != 2 {
		t.Fatalf("needs_you: %+v", got)
	}

	// no draft -> left, options never nil
	in.Draft = &DraftResult{Drafts: []Draft{}}
	got = decideAuto(in)
	if got.Action != autoLeft || got.Options == nil {
		t.Fatalf("no draft: %+v", got)
	}

	// draft still has warnings -> left, never sent
	in.Draft = &DraftResult{Drafts: []Draft{{Text: "Hello. (ok)", QuoteMsgID: "T1",
		Warnings: []style.Warning{{Code: "brackets", Message: "no brackets"}}}}}
	got = decideAuto(in)
	if got.Action != autoLeft || !strings.Contains(got.Reason, "no brackets") ||
		len(got.Options) != 1 || got.Options[0] != "Hello. (ok)" {
		t.Fatalf("warnings: %+v", got)
	}

	// clean draft -> send, quote from the draft
	in.Draft = &DraftResult{Drafts: []Draft{{Text: "تمام 😂", QuoteMsgID: "T9", Warnings: []style.Warning{}}}}
	got = decideAuto(in)
	if got.Action != autoSend || got.Text != "تمام 😂" || got.QuoteID != "T9" {
		t.Fatalf("send: %+v", got)
	}

	// gates still win after a draft (switched off while drafting)
	in.GlobalOn = false
	if got = decideAuto(in); got.Action != autoSkip {
		t.Fatalf("off after draft: %+v", got)
	}
}

func TestAutoChatSkipped(t *testing.T) {
	for _, j := range []string{"", "status@broadcast", "123@broadcast", "1203@newsletter"} {
		if !autoChatSkipped(j) {
			t.Errorf("%q should be skipped", j)
		}
	}
	for _, j := range []string{tSami, "1203@g.us"} {
		if autoChatSkipped(j) {
			t.Errorf("%q should not be skipped", j)
		}
	}
}

// TestAutoInputFor: the flags and counts come from the store.
func TestAutoInputFor(t *testing.T) {
	s, st := tasksServer(t)
	now := time.Now()
	trig := &db.Message{ID: "T1", ChatJID: tSami, Timestamp: now.Unix() - 60}

	in := s.autoInputFor(tSami, trig, now)
	if in.GlobalOn || in.ChatOn || in.MineAfter || in.StaleTrigger {
		t.Fatalf("defaults: %+v", in)
	}

	st.SetAutoReplyEnabled(true)
	on := true
	st.UpdateChatStyle(tSami, db.StylePersonPatch{AutoReply: &on})
	for i := 0; i < 2; i++ {
		st.InsertAutoReply(db.AutoReply{ChatJID: tSami, TriggerMsgID: "S" + string(rune('a'+i)), Status: db.AutoReplySent})
	}
	st.InsertAutoReply(db.AutoReply{ChatJID: "other@s.whatsapp.net", TriggerMsgID: "X", Status: db.AutoReplySent})
	st.InsertAutoReply(db.AutoReply{ChatJID: tSami, TriggerMsgID: "L", Status: db.AutoReplyLeft})
	st.DB.Exec(`INSERT INTO messages (id, chat_jid, sender, content, timestamp, is_from_me) VALUES (?,?,?,?,?,1)`,
		"M1", tSami, tMe, "ok", now.Unix())

	in = s.autoInputFor(tSami, trig, now)
	if !in.GlobalOn || !in.ChatOn || !in.MineAfter || in.ChatSentHour != 2 || in.TotalSentHour != 3 {
		t.Fatalf("after: %+v", in)
	}

	old := &db.Message{ID: "T0", ChatJID: tSami, Timestamp: now.Add(-2 * time.Hour).Unix()}
	if !s.autoInputFor(tSami, old, now).StaleTrigger {
		t.Fatal("2 hour old trigger should be stale")
	}
}

func TestAutoRepliesEndpoints(t *testing.T) {
	s, st := tasksServer(t)
	st.InsertAutoReply(db.AutoReply{ChatJID: tSami, TriggerMsgID: "T1", Status: db.AutoReplyLeft, Reason: "rate limit"})
	id2, _, _ := st.InsertAutoReply(db.AutoReply{ChatJID: tSami, TriggerMsgID: "T2", Status: db.AutoReplySent, Text: "تمام"})

	var out struct {
		Items  []db.AutoReply `json:"items"`
		Unseen int            `json:"unseen"`
	}
	if code := call(t, s.handleAutoReplies, "GET", "/api/v2/auto-replies?unseen=1", nil, &out); code != 200 {
		t.Fatalf("GET = %d", code)
	}
	if len(out.Items) != 2 || out.Unseen != 2 || out.Items[0].TriggerMsgID != "T2" || out.Items[0].Options == nil {
		t.Fatalf("list: %+v", out)
	}

	if code := call(t, s.handleAutoReplies, "POST", "/api/v2/auto-replies/"+strconv.FormatInt(id2, 10)+"/seen", nil, nil); code != 200 {
		t.Fatalf("seen = %d", code)
	}
	call(t, s.handleAutoReplies, "GET", "/api/v2/auto-replies?unseen=1", nil, &out)
	if len(out.Items) != 1 || out.Unseen != 1 {
		t.Fatalf("after seen: %+v", out)
	}
	call(t, s.handleAutoReplies, "POST", "/api/v2/auto-replies/all/seen", nil, nil)
	call(t, s.handleAutoReplies, "GET", "/api/v2/auto-replies", nil, &out)
	if len(out.Items) != 2 || out.Unseen != 0 {
		t.Fatalf("after all: %+v", out)
	}

	// empty log -> items is [] not null
	s2, _ := tasksServer(t)
	var raw map[string]any
	call(t, s2.handleAutoReplies, "GET", "/api/v2/auto-replies", nil, &raw)
	if items, ok := raw["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("empty items: %#v", raw["items"])
	}

	if code := call(t, s.handleAutoReplies, "POST", "/api/v2/auto-replies/abc/seen", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("bad id = %d", code)
	}
}
