package api

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"whatsapp-bridge-v2/internal/db"
)

// Auto reply worker.
//
// It is off unless the global switch (style:auto_enabled) AND the chat's own
// switch (chat_style.auto_reply) are on. It answers in the user's style, in
// text only, as a quoted reply. It never sends voice, never forwards, never
// reacts and never deletes. Anything it does not send goes into the auto
// reply log as "left", so the user can answer it.

const (
	autoDebounce        = 45 * time.Second // people send bursts: wait for the last one
	autoMaxPerChatHour  = 6
	autoMaxTotalHour    = 30
	autoMaxTriggerAge   = 15 * time.Minute // old messages (after a reconnect) are not answered
	autoDraftTimeout    = 3 * time.Minute
	autoSendDelayMin    = 3 * time.Second
	autoSendDelayJitter = 4 * time.Second // so 3-7 s in all
)

// autoAction is what the worker does next.
type autoAction int

const (
	autoSkip  autoAction = iota // do nothing, write nothing
	autoLeft                    // write "left" in the log: the user must answer
	autoDraft                   // ask the model for a draft
	autoSend                    // send the draft
)

// autoInput is everything the decision needs. It has no WhatsApp or model
// in it, so the decision is easy to test.
type autoInput struct {
	GlobalOn      bool
	ChatOn        bool
	ExcludedAI    bool  // hidden, archived or deleted chat
	AIQuestionAt  int64 // someone asked if the replies are AI
	StaleTrigger  bool  // the trigger message is too old
	MineAfter     bool  // I sent a message after the trigger
	AlreadyLogged bool  // this trigger is already in the log
	ChatSentHour  int   // auto replies sent in this chat in the last hour
	TotalSentHour int   // auto replies sent in all chats in the last hour
	// Draft is nil before the model was asked.
	Draft *DraftResult
}

// autoDecision is the result of decideAuto.
type autoDecision struct {
	Action  autoAction
	Reason  string
	Options []string
	Text    string // for autoSend
	QuoteID string // for autoSend (may be "": then quote the trigger)
}

// decideAuto is the auto reply rule, as a pure function.
func decideAuto(in autoInput) autoDecision {
	switch {
	case !in.GlobalOn || !in.ChatOn:
		return autoDecision{Action: autoSkip, Reason: "auto reply is off"}
	case in.ExcludedAI:
		return autoDecision{Action: autoSkip, Reason: "chat is not allowed for AI"}
	case in.AIQuestionAt > 0:
		return autoDecision{Action: autoSkip, Reason: "someone asked if the replies are AI"}
	case in.StaleTrigger:
		return autoDecision{Action: autoSkip, Reason: "message is too old"}
	case in.MineAfter:
		return autoDecision{Action: autoSkip, Reason: "you already answered"}
	case in.AlreadyLogged:
		return autoDecision{Action: autoSkip, Reason: "already handled"}
	case in.ChatSentHour >= autoMaxPerChatHour || in.TotalSentHour >= autoMaxTotalHour:
		return autoDecision{Action: autoLeft, Reason: "rate limit"}
	}
	if in.Draft == nil {
		return autoDecision{Action: autoDraft}
	}
	if nu := in.Draft.NeedsYou; nu != nil {
		reason := nu.Reason
		if reason == "" {
			reason = nu.ReasonCode
		}
		if reason == "" {
			reason = "needs you"
		}
		return autoDecision{Action: autoLeft, Reason: reason, Options: nonNil(nu.Options)}
	}
	if len(in.Draft.Drafts) == 0 {
		return autoDecision{Action: autoLeft, Reason: "no draft", Options: []string{}}
	}
	var warns []string
	for _, d := range in.Draft.Drafts {
		for _, w := range d.Warnings {
			warns = append(warns, w.Message)
		}
	}
	if len(warns) > 0 {
		opts := make([]string, 0, len(in.Draft.Drafts))
		for _, d := range in.Draft.Drafts {
			opts = append(opts, d.Text)
		}
		return autoDecision{Action: autoLeft, Reason: "draft has warnings: " + strings.Join(warns, "; "), Options: opts}
	}
	d := in.Draft.Drafts[0]
	if strings.TrimSpace(d.Text) == "" {
		return autoDecision{Action: autoLeft, Reason: "no draft", Options: []string{}}
	}
	return autoDecision{Action: autoSend, Text: d.Text, QuoteID: d.QuoteMsgID}
}

func nonNil(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

// autoReplier keeps one debounce timer per chat.
type autoReplier struct {
	s      *Server
	mu     sync.Mutex
	timers map[string]*time.Timer
	latest map[string]*db.Message // newest trigger message per chat
	// work makes the chats go one at a time, so the rate limit counts are
	// right and the model is not called many times at once.
	work sync.Mutex
	// runFn does the work for one trigger. It is a.run; tests change it.
	runFn func(jid string, m *db.Message)
}

func newAutoReplier(s *Server) *autoReplier {
	a := &autoReplier{s: s, timers: map[string]*time.Timer{}, latest: map[string]*db.Message{}}
	a.runFn = a.run
	return a
}

// startAutoReplier starts the worker: one goroutine that reads every new
// message. It does nothing for chats where auto reply is off.
func (s *Server) startAutoReplier() {
	if s.client == nil || s.client.Broadcaster == nil {
		return
	}
	a := newAutoReplier(s)
	ch := s.client.Broadcaster.Subscribe("")
	go func() {
		for m := range ch {
			a.safeOnMessage(m)
		}
	}()
}

// safeOnMessage is onMessage with a recover: a panic for one message must
// never stop the loop or the bridge.
func (a *autoReplier) safeOnMessage(m *db.Message) {
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(os.Stderr, "auto reply: panic for a new message: %v\n", p)
		}
	}()
	a.onMessage(m)
}

// autoChatSkipped: chats the worker never answers.
func autoChatSkipped(jid string) bool {
	return jid == "" || jid == "status@broadcast" ||
		strings.HasSuffix(jid, "@broadcast") || strings.HasSuffix(jid, "@newsletter")
}

// chatJIDForms returns the chat JID and its LID / phone twin (if known).
func (s *Server) chatJIDForms(jid string) []string {
	out := []string{jid}
	if s.client != nil {
		if lid := s.client.ResolveLIDForJID(jid); lid != "" && lid != jid {
			out = append(out, lid)
		} else if pn := s.client.ResolvePhoneForLID(jid); pn != "" && pn != jid {
			out = append(out, pn)
		}
	}
	return out
}

// chatExcludedFromAI checks the chat JID and its LID / phone twin.
func (s *Server) chatExcludedFromAI(jid string) bool {
	for _, j := range s.chatJIDForms(jid) {
		if s.store.IsChatExcludedFromAI(j) {
			return true
		}
	}
	return false
}

// autoStyle returns the chat facts for this chat, trying its twin JID too.
func (s *Server) autoStyle(jid string) db.StylePerson {
	var first db.StylePerson
	for i, j := range s.chatJIDForms(jid) {
		p, _ := s.store.GetChatStyle(j)
		if i == 0 {
			first = p
		}
		if p.AutoReply {
			return p
		}
	}
	return first
}

// onMessage (re)arms the chat's timer for a new message from someone else.
// A message from me stops the timer: I am answering myself.
func (a *autoReplier) onMessage(m *db.Message) {
	if m == nil || autoChatSkipped(m.ChatJID) || m.IsEdit || m.IsDeleted {
		return
	}
	if m.IsFromMe {
		a.mu.Lock()
		if t := a.timers[m.ChatJID]; t != nil {
			t.Stop()
			delete(a.timers, m.ChatJID)
			delete(a.latest, m.ChatJID)
		}
		a.mu.Unlock()
		return
	}
	// Cheap checks first, so chats with auto reply off cost almost nothing.
	if !a.s.store.AutoReplyEnabled() {
		return
	}
	p := a.s.autoStyle(m.ChatJID)
	if !p.AutoReply || p.AIQuestionAt > 0 || a.s.chatExcludedFromAI(m.ChatJID) {
		return
	}
	jid := m.ChatJID
	a.mu.Lock()
	defer a.mu.Unlock()
	if t := a.timers[jid]; t != nil {
		t.Stop()
	}
	a.latest[jid] = m
	a.timers[jid] = time.AfterFunc(autoDebounce, func() { a.fire(jid, m) })
}

// fire runs when the chat was quiet for autoDebounce after message m.
// It runs in its own goroutine (time.AfterFunc), so it must recover: a
// panic here would stop the whole bridge.
func (a *autoReplier) fire(jid string, m *db.Message) {
	defer a.recoverFire(jid, m)
	a.mu.Lock()
	if a.latest[jid] != m {
		a.mu.Unlock()
		return // a newer message re-armed the timer
	}
	delete(a.timers, jid)
	delete(a.latest, jid)
	a.mu.Unlock()

	a.work.Lock()
	defer a.work.Unlock()
	a.runFn(jid, m)
}

// recoverFire stops a panic in fire and logs the trigger as "failed".
// It is called with defer, so recover works here.
func (a *autoReplier) recoverFire(jid string, m *db.Message) {
	p := recover()
	if p == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "auto reply: panic in %s: %v\n", jid, p)
	if m == nil || a.s == nil || a.s.store == nil {
		return
	}
	defer func() { recover() }() // the log write must not panic again
	a.s.store.InsertAutoReply(db.AutoReply{
		ChatJID: jid, TriggerMsgID: m.ID, TriggerPreview: cutRunes(m.Content, 160),
		Status: db.AutoReplyFailed, Reason: fmt.Sprintf("panic: %v", p),
	})
}

// newerIncoming returns a message from the other person that came after
// trigger m, or nil. It looks at the timer list first (onMessage armed a
// new timer) and then at the DB (the broadcaster may drop a message).
func (a *autoReplier) newerIncoming(jid string, m *db.Message) *db.Message {
	a.mu.Lock()
	l := a.latest[jid]
	a.mu.Unlock()
	if l != nil && l != m {
		return l
	}
	return a.s.store.LatestIncomingAfter(a.s.chatJIDForms(jid), m.Timestamp)
}

// rearm arms the chat's timer for message n, unless onMessage already did.
func (a *autoReplier) rearm(jid string, n *db.Message) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.timers[jid] != nil {
		return
	}
	a.latest[jid] = n
	a.timers[jid] = time.AfterFunc(autoDebounce, func() { a.fire(jid, n) })
}

// okToSend checks everything again right before the send: the draft and the
// wait can take minutes. It looks at both switches, ai_question_at, the AI
// exclusion (both JID forms), "I answered" and a new message from the other
// person. A new message means: do not send, write nothing, and arm the timer
// again, so the newest message becomes the trigger.
func (a *autoReplier) okToSend(jid string, m *db.Message, draft *DraftResult) bool {
	if n := a.newerIncoming(jid, m); n != nil {
		a.rearm(jid, n)
		return false
	}
	in := a.s.autoInputFor(jid, m, time.Now())
	in.StaleTrigger = false // the age was checked before the draft
	in.Draft = draft
	return decideAuto(in).Action == autoSend
}

// autoInputFor reads the current flags and counts for one trigger.
func (s *Server) autoInputFor(jid string, m *db.Message, now time.Time) autoInput {
	p := s.autoStyle(jid)
	hourAgo := now.Add(-time.Hour).Unix()
	return autoInput{
		GlobalOn:      s.store.AutoReplyEnabled(),
		ChatOn:        p.AutoReply,
		ExcludedAI:    s.chatExcludedFromAI(jid),
		AIQuestionAt:  p.AIQuestionAt,
		StaleTrigger:  m.Timestamp > 0 && now.Sub(time.Unix(m.Timestamp, 0)) > autoMaxTriggerAge+autoDebounce,
		MineAfter:     s.store.HasMyMessageSince(s.chatJIDForms(jid), m.Timestamp),
		AlreadyLogged: s.store.HasAutoReply(jid, m.ID),
		ChatSentHour:  s.store.CountAutoRepliesSent(jid, hourAgo),
		TotalSentHour: s.store.CountAutoRepliesSent("", hourAgo),
	}
}

// run does the whole flow for one trigger message.
func (a *autoReplier) run(jid string, m *db.Message) {
	s := a.s
	in := s.autoInputFor(jid, m, time.Now())
	dec := decideAuto(in)

	preview := s.messagePreview(jid, m.ID, nil)
	if preview == "" {
		preview = cutRunes(m.Content, 160)
	}
	logRow := func(status, reason, text string, opts []string, sentID string) {
		if opts == nil {
			opts = []string{}
		}
		s.store.InsertAutoReply(db.AutoReply{
			ChatJID: jid, TriggerMsgID: m.ID, TriggerPreview: preview,
			Status: status, Reason: reason, Text: text, Options: opts, SentMsgID: sentID,
		})
	}

	switch dec.Action {
	case autoSkip:
		return
	case autoLeft:
		logRow(db.AutoReplyLeft, dec.Reason, "", dec.Options, "")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), autoDraftTimeout)
	defer cancel()
	res, err := s.DraftInMyStyle(ctx, jid, DraftOptions{Mode: DraftModeAuto})
	if errors.Is(err, ErrNotAllowedForAI) {
		return
	}
	if err != nil {
		logRow(db.AutoReplyFailed, "draft failed: "+err.Error(), "", nil, "")
		return
	}
	in.Draft = &res
	dec = decideAuto(in)
	if dec.Action == autoLeft {
		logRow(db.AutoReplyLeft, dec.Reason, "", dec.Options, "")
		return
	}
	if dec.Action != autoSend {
		return
	}

	// Wait a little, like a person typing. Then check everything again:
	// I may have answered, switched it off, or a new message may be in.
	time.Sleep(autoSendDelayMin + time.Duration(rand.Int63n(int64(autoSendDelayJitter))))
	if !a.okToSend(jid, m, in.Draft) {
		return
	}
	quote := dec.QuoteID
	if quote == "" {
		quote = m.ID
	}
	sentID, err := s.sendQuotedReply(context.Background(), jid, quote, dec.Text, "", nil)
	if err != nil {
		logRow(db.AutoReplyFailed, err.Error(), dec.Text, nil, "")
		return
	}
	logRow(db.AutoReplySent, "", dec.Text, nil, sentID)
}

// handleAutoReplies serves the auto reply log.
//
//	GET  /api/v2/auto-replies?unseen=1  -> {items, unseen}
//	POST /api/v2/auto-replies/{id}/seen -> {ok: true}   (id "all" marks all)
func (s *Server) handleAutoReplies(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v2/auto-replies"), "/")
	if rest == "" {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		unseenOnly := r.URL.Query().Get("unseen") == "1"
		rows, err := s.store.ListAutoReplies(unseenOnly, 100)
		if err != nil {
			jsonError(w, 500, "cannot read the auto reply log")
			return
		}
		items := []db.AutoReply{}
		for _, a := range rows {
			if s.canAccessChat(r, a.ChatJID) {
				items = append(items, a)
			}
		}
		unseen := 0
		if all, err := s.store.ListAutoReplies(true, 1000); err == nil {
			for _, a := range all {
				if s.canAccessChat(r, a.ChatJID) {
					unseen++
				}
			}
		}
		jsonOK(w, map[string]any{"items": items, "unseen": unseen})
		return
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[1] != "seen" {
		jsonError(w, 404, "not found")
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if parts[0] == "all" {
		// Only rows of chats this caller can see (hidden chats stay
		// untouched while locked).
		rows, err := s.store.ListAutoReplies(true, 100000)
		if err != nil {
			jsonError(w, 500, "cannot mark seen")
			return
		}
		for _, a := range rows {
			if !s.canAccessChat(r, a.ChatJID) {
				continue
			}
			if err := s.store.MarkAutoReplySeen(a.ID); err != nil {
				jsonError(w, 500, "cannot mark seen")
				return
			}
		}
		jsonOK(w, map[string]any{"ok": true})
		return
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || id <= 0 {
		jsonError(w, 400, fmt.Sprintf("bad id %q", parts[0]))
		return
	}
	chat := s.store.AutoReplyChat(id)
	if chat == "" {
		jsonError(w, 404, "not found")
		return
	}
	if !s.guardChatAccess(w, r, chat) {
		return
	}
	if err := s.store.MarkAutoReplySeen(id); err != nil {
		jsonError(w, 500, "cannot mark seen")
		return
	}
	jsonOK(w, map[string]any{"ok": true})
}
