package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"whatsapp-bridge-v2/internal/extract"
)

// AutoExtractor reads new messages for tasks on a timer, and runs the one-off
// backfill.
//
// Since 2026-11-27 it reads EVERY chat the AI may read (not hidden, archived
// or deleted; no newsletters; no status), not only the chats in circles.
// Each chat waits one interval (default 8 hours) after its last run, and only
// a chat with messages newer than its watermark is read. One run walks the
// due chats one at a time, newest activity first.
//
// Gated behind a sync_state toggle: nothing happens on the timer until the
// user enables it. The backfill is started by hand and does not need it.
type AutoExtractor struct {
	s       *Server
	mu      sync.Mutex
	running bool // true while an auto run or a backfill is going
	current *Run // the run going now, so it can be cancelled
	// currentKind is "auto" or "backfill". Switching auto off stops only an
	// auto run, never the backfill.
	currentKind  string
	lastRunID    string // most recent run, for debugging
	lastTickedAt int64
	// stopAsked is set when auto is switched off before the run exists, so
	// the run is cancelled as soon as it is made.
	stopAsked bool
	// pausedUntil stops the timer until this unix time. Set when a run ends
	// because the engine is down, so the timer does not fail again and
	// again on the next chats.
	pausedUntil int64
	// engineErr is the last "engine not ready" message, so a change is
	// logged once, not on every tick.
	engineErr string
	// ready says whether the engine can answer now. Tests replace it.
	ready func() error
}

const (
	autoExtractEnabledKey  = "auto_extract_enabled"
	autoExtractIntervalKey = "auto_extract_interval_hours"
	autoExtractDefaultHrs  = 8
	// Per-chat cooldown stamp: "auto_extract_chat_last:<jid>" -> unix seconds.
	// It is the hard floor that stops a runaway loop even if the watermark of
	// a chat is missing or stale.
	autoExtractChatLastPrefix = "auto_extract_chat_last:"
	// extractLookbackDays is how far back a chat with no watermark (or an old
	// one) is read. The same window as the first backfill, so the timer never
	// reads years of old history from a chat that wakes up.
	extractLookbackDays = 60
	// deadChatsLimit: this many chats in a row where every model call failed
	// means the engine is down, so the run stops.
	deadChatsLimit = 3
)

func newAutoExtractor(s *Server) *AutoExtractor {
	return &AutoExtractor{s: s, ready: s.engineReady}
}

// noteEngine logs when the engine goes from working to not working, or back.
func (a *AutoExtractor) noteEngine(err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	a.mu.Lock()
	changed := msg != a.engineErr
	a.engineErr = msg
	a.mu.Unlock()
	if !changed {
		return
	}
	if err != nil {
		fmt.Printf("auto-extract: engine not ready, skipping: %v\n", err)
	} else {
		fmt.Println("auto-extract: engine ready again")
	}
}

// pause stops the timer for one interval.
func (a *AutoExtractor) pause() {
	until := time.Now().Unix() + int64(a.intervalHours())*3600
	a.mu.Lock()
	a.pausedUntil = until
	a.mu.Unlock()
	fmt.Printf("auto-extract: engine down, timer paused until %s\n",
		time.Unix(until, 0).Format(time.RFC3339))
}

func (a *AutoExtractor) paused() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return time.Now().Unix() < a.pausedUntil
}

func (a *AutoExtractor) enabled() bool {
	v, _, _ := a.s.store.GetSyncState(autoExtractEnabledKey)
	return v == "1"
}

func (a *AutoExtractor) intervalHours() int {
	v, _, _ := a.s.store.GetSyncState(autoExtractIntervalKey)
	if v == "" {
		return autoExtractDefaultHrs
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return autoExtractDefaultHrs
	}
	return n
}

// lastAutoRun returns the unix time this chat was last read by the timer, or
// 0 if never.
func (a *AutoExtractor) lastAutoRun(jid string) int64 {
	v, _, _ := a.s.store.GetSyncState(autoExtractChatLastPrefix + jid)
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// markAutoRun stamps the cooldown of a chat. Called after the chat's turn,
// and only when the engine answered: a chat that failed because the engine
// was down keeps its old cooldown, so it is read again once the engine is
// back.
func (a *AutoExtractor) markAutoRun(jid string) {
	a.s.store.PutSyncState(autoExtractChatLastPrefix+jid, strconv.FormatInt(time.Now().Unix(), 10))
}

// claim takes the one slot for an auto run or a backfill. False when one is
// already going.
func (a *AutoExtractor) claim(kind string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running {
		return false
	}
	a.running = true
	a.currentKind = kind
	a.stopAsked = false
	return true
}

// setCurrent records the run. If auto was switched off after the claim, the
// run is cancelled at once.
func (a *AutoExtractor) setCurrent(run *Run) {
	a.mu.Lock()
	a.current = run
	a.lastRunID = run.ID
	cancel := a.stopAsked && a.currentKind == "auto"
	a.mu.Unlock()
	if cancel {
		run.Cancel()
	}
}

func (a *AutoExtractor) release() {
	a.mu.Lock()
	a.running = false
	a.current = nil
	a.currentKind = ""
	a.stopAsked = false
	a.mu.Unlock()
}

// Start launches the scheduler goroutine. It ticks every 10 minutes; on each
// tick, if enabled and nothing is going, it reads the due chats.
func (a *AutoExtractor) Start() {
	go func() {
		time.Sleep(30 * time.Second) // let sync settle on boot
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		a.tick()
		for range t.C {
			a.tick()
		}
	}()
}

func (a *AutoExtractor) tick() {
	// Label brand-new introductions on the same cadence. It is a couple of
	// cheap queries and it is independent of task extraction — it must keep
	// working even when auto-extract is switched off, which is why it runs
	// before the enabled() check below.
	if names, err := a.s.store.AutoClassifyIntros(); err == nil && len(names) > 0 {
		fmt.Printf("Intro label applied to %d new chat(s): %v\n", len(names), names)
	}

	a.mu.Lock()
	a.lastTickedAt = time.Now().Unix()
	a.mu.Unlock()
	if !a.enabled() || a.paused() {
		return
	}
	if err := a.ready(); err != nil {
		a.noteEngine(err)
		return
	}
	a.noteEngine(nil)
	jobs := a.dueChats()
	if len(jobs) == 0 {
		return
	}
	if !a.claim("auto") {
		return
	}
	// Re-check: the user may have switched it off while we looked.
	if !a.enabled() {
		a.release()
		return
	}

	label := fmt.Sprintf("Auto-extract: %s", plural(len(jobs), "chat"))
	run, ctx := a.s.runs.StartTagged("chats", "auto", label, "auto")
	a.setCurrent(run)
	fmt.Printf("auto-extract: %d chat(s) run=%s\n", len(jobs), run.ID)

	go func() {
		defer a.release()
		if engineDown := a.s.extractChats(ctx, run, jobs, a.markAutoRun); engineDown {
			a.pause()
		}
	}()
}

// stop cancels the auto run going now, if any. Called when the toggle is
// switched off, so "off" means "stop now". A backfill keeps going: it was
// started by hand and has its own cancel button.
func (a *AutoExtractor) stop() {
	a.mu.Lock()
	run := a.current
	kind := a.currentKind
	if kind == "auto" && run == nil {
		// Claimed, but the run is not made yet: setCurrent cancels it.
		a.stopAsked = true
	}
	a.mu.Unlock()
	if run != nil && kind == "auto" {
		fmt.Printf("auto-extract: disabled, cancelling run=%s\n", run.ID)
		run.Cancel()
	}
}

// chatJob is one chat to read, and the time to read it from.
type chatJob struct {
	JID   string
	Since int64
	// Newest is the chat's newest message, for the order.
	Newest int64
	// LastRun is when the chat was last read (watermark write time).
	LastRun int64
}

// allowedChats lists every chat the AI may read that has messages newer than
// max(its watermark, floor). Each job reads from that point. The newest
// activity comes first.
//
// Left out: hidden, archived and deleted chats (with their LID/phone twins),
// newsletters, status updates and broadcast lists.
func (s *Server) allowedChats(floor int64) []chatJob {
	excluded := map[string]bool{}
	for _, j := range s.store.AIExcludedJIDsWithTwins() {
		excluded[j] = true
	}
	rows, err := s.store.DB.Query(`
		SELECT c.jid,
		       (SELECT COALESCE(MAX(m.timestamp), 0) FROM messages m WHERE m.chat_jid = c.jid),
		       COALESCE(e.last_msg_ts, 0), COALESCE(e.updated_at, 0)
		FROM chats c
		LEFT JOIN chat_extraction_state e ON e.chat_jid = c.jid
		WHERE c.jid NOT LIKE '%@newsletter'
		  AND c.jid NOT LIKE '%@broadcast'
		  AND COALESCE(c.is_archived, 0) = 0
		  AND COALESCE(c.deleted_at, 0) = 0`)
	if err != nil {
		return []chatJob{}
	}
	defer rows.Close()
	out := []chatJob{}
	for rows.Next() {
		var j chatJob
		var wm int64
		if rows.Scan(&j.JID, &j.Newest, &wm, &j.LastRun) != nil {
			continue
		}
		if excluded[j.JID] || j.JID == "status@broadcast" || strings.HasSuffix(j.JID, "@newsletter") {
			continue
		}
		j.Since = max(wm, floor)
		if j.Newest <= j.Since {
			continue
		}
		out = append(out, j)
	}
	sort.SliceStable(out, func(x, y int) bool { return out[x].Newest > out[y].Newest })
	return out
}

// dueChats is what the timer reads next: every allowed chat with new
// messages that is not inside its cooldown, newest activity first.
//
// "Last read" is the newest of the per-chat stamp and the watermark's write
// time. Both are RUN times, never message times: comparing against a message
// time once made a dormant chat look overdue on every tick.
func (a *AutoExtractor) dueChats() []chatJob {
	intervalSec := int64(a.intervalHours()) * 3600
	now := time.Now().Unix()
	floor := now - extractLookbackDays*86400
	out := []chatJob{}
	for _, j := range a.s.allowedChats(floor) {
		last := max(a.lastAutoRun(j.JID), j.LastRun)
		if last > 0 && now-last < intervalSec {
			continue
		}
		out = append(out, j)
	}
	return out
}

// chatOutcome is what one chat gave in a multi-chat run.
type chatOutcome struct {
	Name string
	Kept int
}

// extractChats reads the chats one at a time and reports through the run.
//
// A failing chat does not stop the run: it is logged and the next chat is
// read. Its watermark did not move, so the next run reads it again. But when
// deadChatsLimit chats in a row fail on every model call, the engine is down,
// and going on would only fail the same way, so the run stops.
//
// done, when set, is called after a chat whose turn did not fail on the
// engine.
//
// It returns true when the run ended because the engine is down (it could
// not be built, or deadChatsLimit chats in a row failed on every call).
func (s *Server) extractChats(ctx context.Context, run *Run, jobs []chatJob, done func(jid string)) (engineDown bool) {
	run.SetRunning()

	ex, err := s.extractorFor("", "")
	if err != nil {
		run.Finish(RunFailed, "", "", 0, err.Error())
		return true
	}

	deps := extract.Deps{Store: s.store, Extractor: ex, Loc: extractLocation(), Circles: s.circleClassifier()}
	total := extract.Result{Rejections: map[extract.RejectReason]int{}}
	kept := []chatOutcome{}
	dead, read, failed := 0, 0, 0

	finish := func(status RunStatus, errMsg string) {
		summary := summarise(ex.Name(), total) + fmt.Sprintf("; %s read", plural(read, "chat"))
		if failed > 0 {
			summary += fmt.Sprintf(", %d failed", failed)
		}
		if len(kept) > 0 {
			parts := make([]string, 0, len(kept))
			for _, k := range kept {
				parts = append(parts, fmt.Sprintf("%s %d", k.Name, k.Kept))
			}
			summary += "; themes kept per chat: " + strings.Join(parts, ", ")
		}
		run.Finish(status, "", summary, total.Verified, errMsg)
	}

	for i, job := range jobs {
		if ctx.Err() != nil {
			finish(RunCancelled, "")
			return false
		}
		name := chatLabel(s.store, job.JID)
		run.AddEvent(RunEvent{Kind: "info",
			Text: fmt.Sprintf("[%d/%d] reading %s", i+1, len(jobs), name)})

		res, err := extract.Run(ctx, deps,
			extract.RunSpec{ChatJID: job.JID, Since: job.Since, RunID: run.ID},
			func(msg string) { run.AddEvent(RunEvent{Kind: "info", Text: name + ": " + msg}) })
		if ctx.Err() != nil {
			addTotals(&total, res)
			finish(RunCancelled, "")
			return false
		}
		read++
		addTotals(&total, res)
		if err != nil {
			// The chat could not be read at all (not a model failure).
			failed++
			run.AddEvent(RunEvent{Kind: "info", Text: name + " skipped: " + err.Error()})
			if done != nil {
				done(job.JID)
			}
			continue
		}

		switch {
		case res.FailedChunks > 0 && len(res.ChunkMS) == 0:
			// Every model call for this chat failed.
			failed++
			dead++
			run.AddEvent(RunEvent{Kind: "error", Text: name + " failed: " + res.LastError})
			if dead >= deadChatsLimit {
				finish(RunFailed, fmt.Sprintf(
					"stopped: %d chats in a row failed on every call, the engine looks down (%s)",
					dead, res.LastError))
				return true
			}
			continue
		case res.FailedChunks > 0:
			failed++
			dead = 0
			run.AddEvent(RunEvent{Kind: "error",
				Text: name + " stopped early, will be read again: " + res.LastError})
		case len(res.ChunkMS) > 0:
			dead = 0
		}

		if done != nil {
			done(job.JID)
		}
		if res.Verified > 0 {
			kept = append(kept, chatOutcome{Name: name, Kept: res.Verified})
		}
		run.AddEvent(RunEvent{Kind: "info",
			Text: fmt.Sprintf("%s: %s kept", name, plural(res.Verified, "theme"))})
	}
	finish(RunDone, "")
	return false
}

func addTotals(total *extract.Result, res extract.Result) {
	total.Chunks += res.Chunks
	total.Skipped += res.Skipped
	total.Proposed += res.Proposed
	total.Verified += res.Verified
	total.Rejected += res.Rejected
	total.Completions += res.Completions
	for reason, n := range res.Rejections {
		total.Rejections[reason] += n
	}
}

// handleExtractionBackfill starts the one-off backfill: ONE background run
// that reads every allowed chat, one at a time, from max(watermark,
// now - days). It refuses to start while an auto run or a backfill is going.
//
//	POST /api/v2/extractions/backfill {"days":60} -> {run_id, chats, days}
func (s *Server) handleExtractionBackfill(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if s.autoExtract == nil {
		jsonError(w, 503, "auto-extract not initialised")
		return
	}
	var req struct {
		Days int `json:"days"`
	}
	decodeJSON(r, &req)
	if req.Days == 0 {
		req.Days = extractLookbackDays
	}
	if req.Days < 1 || req.Days > 365 {
		jsonError(w, 400, "days must be between 1 and 365")
		return
	}
	a := s.autoExtract
	if !a.claim("backfill") {
		jsonError(w, 409, "an auto-extract run or a backfill is already running")
		return
	}
	floor := time.Now().Unix() - int64(req.Days)*86400
	jobs := s.allowedChats(floor)
	label := fmt.Sprintf("Backfill: last %d days, %s", req.Days, plural(len(jobs), "chat"))
	run, ctx := s.runs.StartTagged("backfill", strconv.Itoa(req.Days), label, "manual")
	a.setCurrent(run)

	go func() {
		defer a.release()
		s.extractChats(ctx, run, jobs, nil)
	}()
	jsonOK(w, map[string]any{"run_id": run.ID, "chats": len(jobs), "days": req.Days})
}

// status returns the auto-extractor's current state for the UI.
type autoStatus struct {
	Enabled       bool   `json:"enabled"`
	IntervalHours int    `json:"interval_hours"`
	Running       bool   `json:"running"`
	RunningKind   string `json:"running_kind,omitempty"`
	LastRunID     string `json:"last_run_id,omitempty"`
	LastTickedAt  int64  `json:"last_ticked_at,omitempty"`
	// PausedUntil is set while the timer waits because the engine was down.
	PausedUntil int64 `json:"paused_until,omitempty"`
}

func (a *AutoExtractor) status() autoStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	paused := a.pausedUntil
	if paused <= time.Now().Unix() {
		paused = 0
	}
	return autoStatus{
		Enabled:       a.enabled(),
		IntervalHours: a.intervalHours(),
		Running:       a.running,
		RunningKind:   a.currentKind,
		LastRunID:     a.lastRunID,
		LastTickedAt:  a.lastTickedAt,
		PausedUntil:   paused,
	}
}

// handleAutoExtract returns/updates the auto-extractor status + toggle.
//
//	GET  /api/v2/extractions/auto         -> current status
//	POST /api/v2/extractions/auto         -> {enabled?, interval_hours?}
func (s *Server) handleAutoExtract(w http.ResponseWriter, r *http.Request) {
	if s.autoExtract == nil {
		jsonError(w, 503, "auto-extract not initialised")
		return
	}
	a := s.autoExtract
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, a.status())
	case http.MethodPost:
		var req struct {
			Enabled       *bool `json:"enabled,omitempty"`
			IntervalHours *int  `json:"interval_hours,omitempty"`
		}
		decodeJSON(r, &req)
		if req.IntervalHours != nil && *req.IntervalHours >= 1 {
			s.store.PutSyncState(autoExtractIntervalKey, strconv.Itoa(*req.IntervalHours))
		}
		if req.Enabled != nil {
			val := "0"
			if *req.Enabled {
				val = "1"
			}
			s.store.PutSyncState(autoExtractEnabledKey, val)
			if *req.Enabled {
				go a.tick() // give the user immediate feedback
			} else {
				a.stop() // kill any in-flight auto run immediately
			}
		}
		jsonOK(w, a.status())
	default:
		methodNotAllowed(w)
	}
}
