package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/style"
)

// ErrNotAllowedForAI means the chat is hidden, archived or deleted, so the AI
// must not read it or write in it.
var ErrNotAllowedForAI = errors.New("AI features are disabled for hidden and archived chats")

// Draft modes.
const (
	DraftModeSuggest = "suggest" // 2-3 drafts the user picks from
	DraftModeAuto    = "auto"    // at most one draft, for the auto reply worker
)

// DraftOptions changes how DraftInMyStyle drafts.
type DraftOptions struct {
	// Instruction is what the user wants to say, or a fix ("shorter").
	Instruction string
	// Remember saves Instruction as a correction for this chat.
	Remember bool
	// Mode is DraftModeSuggest (default) or DraftModeAuto.
	Mode string
}

// Draft is one reply the user can send.
type Draft struct {
	Text         string          `json:"text"`
	Style        string          `json:"style"`
	Reason       string          `json:"reason"`
	QuoteMsgID   string          `json:"quote_msg_id"`
	QuotePreview string          `json:"quote_preview"`
	Warnings     []style.Warning `json:"warnings"`
}

// NeedsYou means the model did not draft: the user must answer this one.
type NeedsYou struct {
	ReasonCode     string   `json:"reason_code"` // secret_request, decision, unknown, ai_question
	Reason         string   `json:"reason"`
	MessageID      string   `json:"message_id"`
	MessagePreview string   `json:"message_preview"`
	Options        []string `json:"options"`
}

// DraftResult is what DraftInMyStyle returns.
type DraftResult struct {
	Drafts       []Draft   `json:"drafts"`
	NeedsYou     *NeedsYou `json:"needs_you"`
	StatsSummary string    `json:"stats_summary"`
	NewestTS     int64     `json:"newest_ts"`
}

// The reason codes the model may give for needs_you.
var needsYouCodes = map[string]bool{"secret_request": true, "decision": true, "unknown": true, "ai_question": true}

// handleDraftReplies drafts replies in the user's own style for one chat.
//
// POST /api/v2/chats/{jid}/draft-replies  body (optional): {instruction, remember}
//
//	-> { drafts: Draft[], needs_you: NeedsYou|null, stats_summary, newest_ts }
func (s *Server) handleDraftReplies(w http.ResponseWriter, r *http.Request, jid string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if jid == "" {
		jsonError(w, 400, "jid required")
		return
	}
	if s.notAllowedForAI(w, jid) {
		return
	}
	var body struct {
		Instruction string `json:"instruction"`
		Remember    bool   `json:"remember"`
	}
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		jsonError(w, 400, "bad JSON")
		return
	}
	res, err := s.DraftInMyStyle(r.Context(), jid, DraftOptions{
		Instruction: body.Instruction, Remember: body.Remember, Mode: DraftModeSuggest,
	})
	if errors.Is(err, ErrNotAllowedForAI) {
		jsonError(w, 403, err.Error())
		return
	}
	if err != nil {
		jsonError(w, 500, "draft generation failed")
		return
	}
	jsonOK(w, res)
}

// draftAgentOut is the JSON the draft-reply.mjs sidecar prints.
type draftAgentOut struct {
	OK     bool `json:"ok"`
	Drafts []struct {
		Text       string `json:"text"`
		Style      string `json:"style"`
		Reason     string `json:"reason"`
		QuoteMsgID string `json:"quote_msg_id"`
	} `json:"drafts"`
	NeedsYou *struct {
		ReasonCode string   `json:"reason_code"`
		Reason     string   `json:"reason"`
		MessageID  string   `json:"message_id"`
		Options    []string `json:"options"`
	} `json:"needs_you"`
}

// callDraftAgent runs the sidecar once with this input.
func (s *Server) callDraftAgent(ctx context.Context, input map[string]any) (draftAgentOut, error) {
	in, _ := json.Marshal(input)
	var out string
	var err error
	if s.draftAgent != nil {
		out, err = s.draftAgent(ctx, string(in))
	} else {
		out, err = s.runAgentTracked(ctx, 2*time.Minute, string(in), nil, "draft-reply.mjs")
	}
	var res draftAgentOut
	if line := lastJSONLine(out); line != nil {
		json.Unmarshal(line, &res)
	}
	if err != nil && !res.OK {
		return res, err
	}
	return res, nil
}

// DraftInMyStyle drafts replies for one chat in the user's own style.
//
// It loads the user's texts and the other side's texts, builds the style
// stats, adds the memory (person facts, corrections, about text), and asks
// the model. Then the checker runs on each draft. If any draft has a
// warning, the model gets ONE more round with the warnings listed.
//
// It has no http types, so the auto reply worker can call it too.
func (s *Server) DraftInMyStyle(ctx context.Context, jid string, opt DraftOptions) (DraftResult, error) {
	res := DraftResult{Drafts: []Draft{}}
	if jid == "" {
		return res, errors.New("jid required")
	}
	if s.store.IsChatExcludedFromAI(jid) {
		return res, ErrNotAllowedForAI
	}
	if opt.Mode != DraftModeAuto {
		opt.Mode = DraftModeSuggest
	}
	opt.Instruction = strings.TrimSpace(opt.Instruction)

	isGroup := strings.HasSuffix(jid, "@g.us")
	kind, entityType := "contact", db.ProfileContact
	if isGroup {
		kind, entityType = "group", db.ProfileGroup
	}
	var profile string
	if p, _ := s.store.GetProfile(entityType, jid); p != nil && p.Status == db.ProfileOK {
		profile = p.Description
	}
	person, _ := s.store.GetChatStyle(jid)
	corrections, _ := s.store.CorrectionsForDraft(jid)
	stats := s.chatStyleStats(jid)
	recent := s.recentForDraft(jid, 40)
	res.StatsSummary = stats.Summary
	byID := map[string]draftMsg{}
	for _, m := range recent {
		byID[m.ID] = m
		if m.TS > res.NewestTS {
			res.NewestTS = m.TS
		}
	}

	corrLines := make([]string, 0, len(corrections))
	for _, c := range corrections {
		where := "all chats"
		if c.ChatJID != "" {
			where = "this chat"
		}
		corrLines = append(corrLines, time.Unix(c.CreatedAt, 0).Format("2006-01-02")+" ("+where+"): "+c.Text)
	}

	input := map[string]any{
		"kind":            kind,
		"chat_label":      s.store.ChatName(jid),
		"profile":         profile,
		"stats":           stats,
		"about":           s.store.StyleAbout(),
		"corrections":     corrLines,
		"person":          map[string]string{"gender": person.Gender, "nickname": person.Nickname, "relation": person.Relation},
		"instruction":     opt.Instruction,
		"mode":            opt.Mode,
		"recent_messages": recent,
	}

	out, err := s.callDraftAgent(ctx, input)
	if err != nil {
		return res, err
	}
	// Save the correction only now: when the agent call fails, the user
	// tries again, and the same correction must not be saved twice.
	if opt.Remember && opt.Instruction != "" {
		if _, err := s.store.AddStyleCorrection(jid, opt.Instruction); err != nil {
			return res, err
		}
	}
	maxDrafts := 3
	if opt.Mode == DraftModeAuto {
		maxDrafts = 1
	}
	check := func(o draftAgentOut) []Draft {
		ds := []Draft{}
		for _, d := range o.Drafts {
			text := strings.TrimSpace(d.Text)
			if text == "" || len(ds) >= maxDrafts {
				continue
			}
			q := d.QuoteMsgID
			if _, ok := byID[q]; !ok {
				q = "" // the model named a message we did not give it
			}
			ds = append(ds, Draft{
				Text: text, Style: d.Style, Reason: d.Reason, QuoteMsgID: q,
				Warnings: style.Check(text, stats, style.Opts{
					Gender: person.Gender, Howto: strings.EqualFold(d.Style, "howto"),
				}),
			})
		}
		return ds
	}

	drafts := check(out)
	if out.NeedsYou == nil && hasWarnings(drafts) {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		fix := make([]map[string]any, 0, len(drafts))
		for _, d := range drafts {
			msgs := make([]string, 0, len(d.Warnings))
			for _, w := range d.Warnings {
				msgs = append(msgs, w.Message)
			}
			fix = append(fix, map[string]any{"text": d.Text, "quote_msg_id": d.QuoteMsgID, "warnings": msgs})
		}
		input["warnings_to_fix"] = fix
		// One rewrite round. If it fails, keep the first drafts with their warnings.
		if out2, err := s.callDraftAgent(ctx, input); err == nil {
			if out2.NeedsYou != nil {
				out, drafts = out2, []Draft{}
			} else if d2 := check(out2); len(d2) > 0 {
				drafts = d2
			}
		}
	}

	if out.NeedsYou != nil {
		n := out.NeedsYou
		code := n.ReasonCode
		if !needsYouCodes[code] {
			code = "unknown"
		}
		mid := n.MessageID
		if _, ok := byID[mid]; !ok {
			mid = ""
		}
		opts := []string{}
		for _, o := range n.Options {
			if o = strings.TrimSpace(o); o != "" {
				opts = append(opts, o)
			}
		}
		res.NeedsYou = &NeedsYou{
			ReasonCode: code, Reason: n.Reason, MessageID: mid,
			MessagePreview: s.messagePreview(jid, mid, byID), Options: opts,
		}
		if code == "ai_question" {
			s.store.SetAIQuestionAt(jid, time.Now().Unix())
		}
		drafts = []Draft{}
	}
	for i := range drafts {
		drafts[i].QuotePreview = s.messagePreview(jid, drafts[i].QuoteMsgID, byID)
	}
	res.Drafts = drafts
	return res, nil
}

func hasWarnings(ds []Draft) bool {
	for _, d := range ds {
		if len(d.Warnings) > 0 {
			return true
		}
	}
	return false
}

// draftMsg is one recent message as the model sees it. The id lets the
// model name the message a draft answers (quote_msg_id).
type draftMsg struct {
	ID   string `json:"id"`
	Me   bool   `json:"me"`
	Who  string `json:"who"`
	Text string `json:"text"`
	Time string `json:"time"`
	TS   int64  `json:"-"`
}

// recentForDraft returns the last n messages of a chat, oldest first. Voice
// notes and pictures get their transcript or description when we have one.
func (s *Server) recentForDraft(jid string, n int) []draftMsg {
	rows, err := s.store.DB.Query(`SELECT id, is_from_me,
		COALESCE(NULLIF(sender_name,''), NULLIF(push_name,''), '') AS who,
		COALESCE(content,''), COALESCE(media_type,''), timestamp
		FROM messages WHERE chat_jid = ? AND is_deleted = 0
		ORDER BY timestamp DESC LIMIT ?`, jid, n)
	if err != nil {
		return []draftMsg{}
	}
	type row struct {
		m     draftMsg
		media string
	}
	var list []row
	for rows.Next() {
		var r row
		if rows.Scan(&r.m.ID, &r.m.Me, &r.m.Who, &r.m.Text, &r.media, &r.m.TS) != nil {
			continue
		}
		list = append(list, r)
	}
	rows.Close()

	refs := []db.MediaRef{}
	for _, r := range list {
		if r.media != "" {
			refs = append(refs, db.MediaRef{ChatJID: jid, MessageID: r.m.ID})
		}
	}
	media := s.store.LoadMediaUnderstanding(refs)

	out := make([]draftMsg, 0, len(list))
	for i := len(list) - 1; i >= 0; i-- {
		r := list[i]
		m := r.m
		m.Text = strings.TrimSpace(m.Text)
		if r.media != "" {
			e := media[jid+"|"+m.ID]
			extra := e.Transcript
			if extra == "" {
				extra = e.Description
			}
			tag := "[" + r.media + "]"
			if extra != "" {
				tag = "[" + r.media + ": " + strings.TrimSpace(extra) + "]"
			}
			m.Text = strings.TrimSpace(tag + " " + m.Text)
		}
		if m.Text == "" {
			continue
		}
		m.Text = cutRunes(m.Text, 600)
		if m.Me {
			m.Who = "Me"
		} else if m.Who == "" {
			m.Who = "Them"
		}
		m.Time = time.Unix(m.TS, 0).Format("Mon 02/01 15:04")
		out = append(out, m)
	}
	return out
}

// chatStyleStats builds the style stats from the last ~400 text messages of
// a chat (no media, no deleted messages).
func (s *Server) chatStyleStats(jid string) style.Stats {
	var mine, theirs []string
	rows, err := s.store.DB.Query(`SELECT is_from_me, content FROM messages
		WHERE chat_jid = ? AND COALESCE(content,'') != '' AND COALESCE(media_type,'') = '' AND is_deleted = 0
		ORDER BY timestamp DESC LIMIT 400`, jid)
	if err == nil {
		for rows.Next() {
			var me bool
			var body string
			if rows.Scan(&me, &body) != nil {
				continue
			}
			if me {
				mine = append(mine, body)
			} else {
				theirs = append(theirs, body)
			}
		}
		rows.Close()
	}
	reverse(mine)
	reverse(theirs)
	return style.Compute(mine, theirs)
}

// messagePreview is a short one-line view of a message, from the recent list
// or else from the database.
func (s *Server) messagePreview(jid, id string, byID map[string]draftMsg) string {
	if id == "" {
		return ""
	}
	if m, ok := byID[id]; ok {
		return cutRunes(style.OneLine(m.Text), 160)
	}
	var body, media string
	s.store.DB.QueryRow(`SELECT COALESCE(content,''), COALESCE(media_type,'') FROM messages
		WHERE chat_jid = ? AND id = ?`, jid, id).Scan(&body, &media)
	if body == "" && media != "" {
		body = "[" + media + "]"
	}
	return cutRunes(style.OneLine(body), 160)
}

func reverse(xs []string) {
	for i, j := 0, len(xs)-1; i < j; i, j = i+1, j-1 {
		xs[i], xs[j] = xs[j], xs[i]
	}
}

func cutRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
