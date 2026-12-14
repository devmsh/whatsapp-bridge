package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

const tStyleChat = "222222@s.whatsapp.net"

// seedStyleChat adds a short chat: my texts are short, with 😂 and no full stops.
func seedStyleChat(t *testing.T, st *db.Store) {
	t.Helper()
	msgs := []struct {
		id   string
		me   bool
		text string
	}{
		{"T1", false, "ايه رايك في التصميم"},
		{"M1", true, "جامد يسطا 😂"},
		{"T2", false, "طيب امتى نخلص"},
		{"M2", true, "قريب ان شاء الله"},
		{"T3", false, "شفت الماتش امبارح"},
		{"M3", true, "😂😂 اه شفته"},
		{"M4", true, "تمام"},
		{"M5", true, "ماشي يا صحبي"},
		{"T4", false, "عامل ايه النهارده"},
	}
	for i, m := range msgs {
		sender := tStyleChat
		if m.me {
			sender = tMe
		}
		if _, err := st.DB.Exec(`INSERT INTO messages (id, chat_jid, sender, content, timestamp, is_from_me)
			VALUES (?,?,?,?,?,?)`, m.id, tStyleChat, sender, m.text, 1000+i, m.me); err != nil {
			t.Fatal(err)
		}
	}
}

// fakeDraftAgent returns the given outputs in order and keeps every input.
func fakeDraftAgent(outs ...string) (func(context.Context, string) (string, error), *[]map[string]any) {
	var inputs []map[string]any
	n := 0
	return func(_ context.Context, stdin string) (string, error) {
		var in map[string]any
		json.Unmarshal([]byte(stdin), &in)
		inputs = append(inputs, in)
		if n >= len(outs) {
			return "", errors.New("no more outputs")
		}
		n++
		return "log line\n" + outs[n-1] + "\n", nil
	}, &inputs
}

// TestDraftInMyStyleRewrite: the first draft has warnings, so the model gets
// one more round with the warnings; the clean rewrite is returned with its
// quote preview.
func TestDraftInMyStyleRewrite(t *testing.T) {
	s, st := tasksServer(t)
	seedStyleChat(t, st)
	st.UpdateChatStyle(tStyleChat, db.StylePersonPatch{Nickname: strp("سامي")})
	st.AddStyleCorrection("", "no full stops ever")
	agent, inputs := fakeDraftAgent(
		`{"ok":true,"drafts":[{"text":"الحمد لله. تمام (كله كويس).","style":"plain","reason":"r","quote_msg_id":"T4"}],"needs_you":null}`,
		`{"ok":true,"drafts":[{"text":"تمام يسطا 😂","style":"plain","reason":"r","quote_msg_id":"T4"}],"needs_you":null}`,
	)
	s.draftAgent = agent

	res, err := s.DraftInMyStyle(context.Background(), tStyleChat, DraftOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(*inputs) != 2 {
		t.Fatalf("want 2 agent calls, got %d", len(*inputs))
	}
	first, second := (*inputs)[0], (*inputs)[1]
	if first["mode"] != "suggest" || first["warnings_to_fix"] != nil {
		t.Errorf("first input: mode %v fix %v", first["mode"], first["warnings_to_fix"])
	}
	if p, _ := first["person"].(map[string]any); p["nickname"] != "سامي" {
		t.Errorf("person not in input: %v", first["person"])
	}
	if c, _ := first["corrections"].([]any); len(c) != 1 || !strings.Contains(c[0].(string), "all chats") {
		t.Errorf("corrections: %v", first["corrections"])
	}
	if rm, _ := first["recent_messages"].([]any); len(rm) != 9 || rm[0].(map[string]any)["id"] != "T1" {
		t.Errorf("recent messages must be oldest first with ids: %v", first["recent_messages"])
	}
	if fix, _ := second["warnings_to_fix"].([]any); len(fix) != 1 {
		t.Errorf("second input must list the warnings: %v", second["warnings_to_fix"])
	}
	if len(res.Drafts) != 1 || res.Drafts[0].Text != "تمام يسطا 😂" || len(res.Drafts[0].Warnings) != 0 {
		t.Fatalf("drafts: %+v", res.Drafts)
	}
	if res.Drafts[0].QuoteMsgID != "T4" || res.Drafts[0].QuotePreview != "عامل ايه النهارده" {
		t.Errorf("quote: %+v", res.Drafts[0])
	}
	if res.NeedsYou != nil || res.StatsSummary == "" || res.NewestTS != 1008 {
		t.Errorf("result: %+v", res)
	}
}

// TestDraftInMyStyleNeedsYou: an "is this AI?" question gives needs_you, no
// drafts, and marks the chat.
func TestDraftInMyStyleNeedsYou(t *testing.T) {
	s, st := tasksServer(t)
	seedStyleChat(t, st)
	agent, _ := fakeDraftAgent(`{"ok":true,"drafts":[],"needs_you":{"reason_code":"ai_question","reason":"asks if AI","message_id":"T4","options":["انا والله"," "]}}`)
	s.draftAgent = agent
	res, err := s.DraftInMyStyle(context.Background(), tStyleChat, DraftOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.NeedsYou == nil || res.NeedsYou.ReasonCode != "ai_question" || res.NeedsYou.MessagePreview == "" ||
		len(res.NeedsYou.Options) != 1 || res.Drafts == nil || len(res.Drafts) != 0 {
		t.Fatalf("needs_you: %+v drafts %v", res.NeedsYou, res.Drafts)
	}
	if p, _ := st.GetChatStyle(tStyleChat); p.AIQuestionAt == 0 {
		t.Error("ai_question_at must be set")
	}
}

// TestDraftInMyStyleAutoRemember: auto mode keeps one draft; remember saves
// the instruction; a quote id we did not give is dropped.
func TestDraftInMyStyleAutoRemember(t *testing.T) {
	s, st := tasksServer(t)
	seedStyleChat(t, st)
	agent, inputs := fakeDraftAgent(`{"ok":true,"drafts":[{"text":"تمام","quote_msg_id":"NOPE"},{"text":"ماشي"},{"text":"اوك"}]}`)
	s.draftAgent = agent
	res, err := s.DraftInMyStyle(context.Background(), tStyleChat, DraftOptions{Mode: DraftModeAuto, Instruction: "shorter", Remember: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Drafts) != 1 || res.Drafts[0].QuoteMsgID != "" {
		t.Fatalf("auto: %+v", res.Drafts)
	}
	if (*inputs)[0]["mode"] != "auto" || (*inputs)[0]["instruction"] != "shorter" {
		t.Errorf("input: %v", (*inputs)[0])
	}
	if c, _ := st.ListChatCorrections(tStyleChat); len(c) != 1 || c[0].Text != "shorter" {
		t.Errorf("remember: %+v", c)
	}
}

// TestDraftInMyStyleRememberAfterAgent: when the agent call fails, the
// correction is not saved.
func TestDraftInMyStyleRememberAfterAgent(t *testing.T) {
	s, st := tasksServer(t)
	seedStyleChat(t, st)
	agent, _ := fakeDraftAgent() // no outputs: every call fails
	s.draftAgent = agent
	if _, err := s.DraftInMyStyle(context.Background(), tStyleChat, DraftOptions{Instruction: "shorter", Remember: true}); err == nil {
		t.Fatal("want an error from the agent")
	}
	if c, _ := st.ListChatCorrections(tStyleChat); len(c) != 0 {
		t.Errorf("no correction expected after a failed call: %+v", c)
	}
}

// TestDraftInMyStyleNotAllowed: a hidden chat never reaches the model.
func TestDraftInMyStyleNotAllowed(t *testing.T) {
	s, st := tasksServer(t)
	st.HideChat(tStyleChat)
	agent, inputs := fakeDraftAgent(`{"ok":true,"drafts":[{"text":"x"}]}`)
	s.draftAgent = agent
	if _, err := s.DraftInMyStyle(context.Background(), tStyleChat, DraftOptions{}); !errors.Is(err, ErrNotAllowedForAI) {
		t.Fatalf("want ErrNotAllowedForAI, got %v", err)
	}
	if len(*inputs) != 0 {
		t.Fatal("the model must not be called")
	}
}

// TestDraftRepliesHandler: the handler returns the contract shape.
func TestDraftRepliesHandler(t *testing.T) {
	s, st := tasksServer(t)
	seedStyleChat(t, st)
	agent, _ := fakeDraftAgent(`{"ok":true,"drafts":[{"text":"تمام يسطا","quote_msg_id":"T4"}]}`)
	s.draftAgent = agent
	var out map[string]any
	code := call(t, s.handleChatByJID, "POST", "/api/v2/chats/"+tStyleChat+"/draft-replies", map[string]any{"instruction": ""}, &out)
	if code != 200 {
		t.Fatalf("code %d %v", code, out)
	}
	for _, k := range []string{"drafts", "needs_you", "stats_summary", "newest_ts"} {
		if _, ok := out[k]; !ok {
			t.Errorf("missing %s", k)
		}
	}
	d := out["drafts"].([]any)[0].(map[string]any)
	if w, ok := d["warnings"].([]any); !ok || len(w) != 0 {
		t.Errorf("warnings must be [] not null: %v", d["warnings"])
	}
}

// TestStyleEndpoints: chat style GET/PUT, global settings, corrections, check.
func TestStyleEndpoints(t *testing.T) {
	s, st := tasksServer(t)
	seedStyleChat(t, st)
	base := "/api/v2/chats/" + tStyleChat + "/style"

	var got struct {
		Stats       map[string]any  `json:"stats"`
		Person      db.StylePerson  `json:"person"`
		Corrections []db.Correction `json:"corrections"`
	}
	if code := call(t, s.handleChatByJID, "GET", base, nil, &got); code != 200 {
		t.Fatalf("GET style: %d", code)
	}
	if got.Stats["my_count"].(float64) != 5 || got.Stats["their_count"].(float64) != 4 || got.Corrections == nil {
		t.Fatalf("stats: %v", got.Stats)
	}
	if code := call(t, s.handleChatByJID, "PUT", base, map[string]any{"gender": "robot"}, nil); code != 400 {
		t.Errorf("bad gender: %d", code)
	}
	var put struct {
		Person db.StylePerson `json:"person"`
	}
	call(t, s.handleChatByJID, "PUT", base, map[string]any{"gender": "Female", "auto_reply": true}, &put)
	if put.Person.Gender != "female" || !put.Person.AutoReply {
		t.Fatalf("put: %+v", put.Person)
	}

	var settings map[string]any
	call(t, s.handleStyle, "PUT", "/api/v2/style", map[string]any{"about": "I am short", "auto_enabled": true}, &settings)
	if settings["about"] != "I am short" || settings["auto_enabled"] != true || settings["tts_ready"] != false {
		t.Fatalf("settings: %v", settings)
	}
	if ac := settings["auto_chats"].([]any); len(ac) != 1 || ac[0].(map[string]any)["jid"] != tStyleChat {
		t.Errorf("auto chats: %v", settings["auto_chats"])
	}

	var c db.Correction
	if code := call(t, s.handleStyle, "POST", "/api/v2/style/corrections", map[string]any{"chat_jid": tStyleChat, "text": "no hearts"}, &c); code != 200 || c.ID == 0 {
		t.Fatalf("add correction: %d %+v", code, c)
	}
	if code := call(t, s.handleStyle, "POST", "/api/v2/style/corrections", map[string]any{"text": " "}, nil); code != 400 {
		t.Errorf("empty text: %d", code)
	}
	call(t, s.handleStyle, "GET", "/api/v2/style", nil, &settings)
	if len(settings["corrections"].([]any)) != 1 {
		t.Errorf("corrections: %v", settings["corrections"])
	}
	var ok map[string]bool
	if code := call(t, s.handleStyle, "DELETE", fmt.Sprintf("/api/v2/style/corrections/%d", c.ID), nil, &ok); code != 200 || !ok["ok"] {
		t.Errorf("delete: %d", code)
	}

	var chk struct {
		Warnings []struct{ Code string } `json:"warnings"`
	}
	call(t, s.handleStyle, "POST", "/api/v2/style/check", map[string]any{"chat_jid": tStyleChat, "text": "تسلم ❤️"}, &chk)
	if len(chk.Warnings) != 1 || chk.Warnings[0].Code != "heart_to_woman" {
		t.Errorf("check: %+v", chk.Warnings)
	}
	call(t, s.handleStyle, "POST", "/api/v2/style/check", map[string]any{"text": "تمام"}, &chk)
	if chk.Warnings == nil || len(chk.Warnings) != 0 {
		t.Errorf("clean check: %+v", chk.Warnings)
	}
}

func strp(s string) *string { return &s }
