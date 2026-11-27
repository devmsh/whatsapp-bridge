package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
)

// newTestAutoExtractor builds an AutoExtractor backed by a throwaway store.
func newTestAutoExtractor(t *testing.T) (*AutoExtractor, *db.Store) {
	t.Helper()
	st, err := db.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{store: st, runs: newRunManager(st)}
	s.autoExtract = newAutoExtractor(s)
	return s.autoExtract, st
}

// markExtracted writes a watermark row: last_msg_ts is a *message* time,
// updated_at is the *run* time.
func markExtracted(t *testing.T, st *db.Store, jid string, lastMsgTS, updatedAt int64) {
	t.Helper()
	if _, err := st.DB.Exec(`INSERT INTO chat_extraction_state
		(chat_jid, last_msg_ts, last_session_id, updated_at) VALUES (?,?,?,?)
		ON CONFLICT(chat_jid) DO UPDATE SET
			last_msg_ts = excluded.last_msg_ts,
			updated_at  = excluded.updated_at`,
		jid, lastMsgTS, "sess", updatedAt); err != nil {
		t.Fatalf("mark %s: %v", jid, err)
	}
}

// addChat stores a chat with one message per timestamp given. The text has a
// question mark, so the chunk is never skipped without a model call.
func addChat(t *testing.T, st *db.Store, jid string, ts ...int64) {
	t.Helper()
	if err := st.StoreChat(&db.Chat{JID: jid, Name: jid}); err != nil {
		t.Fatalf("StoreChat: %v", err)
	}
	for i, x := range ts {
		if err := st.StoreMessage(&db.Message{ID: jid + "-" + strconv.Itoa(i), ChatJID: jid,
			IsGroup: strings.HasSuffix(jid, "@g.us"), Sender: "966500000001@s.whatsapp.net",
			Content: "can you send the report?", Timestamp: x, MessageType: "text"}); err != nil {
			t.Fatalf("StoreMessage: %v", err)
		}
	}
}

func dueJIDs(a *AutoExtractor) []string {
	out := []string{}
	for _, j := range a.dueChats() {
		out = append(out, j.JID)
	}
	return out
}

// TestDueChatsEveryAllowedChat — the timer reads any chat with new messages,
// not only circle chats, newest first; it skips hidden, archived, deleted,
// newsletter and status chats, chats with nothing new, and chats inside
// their cooldown.
func TestDueChatsEveryAllowedChat(t *testing.T) {
	a, st := newTestAutoExtractor(t)
	st.PutSyncState(autoExtractIntervalKey, "8")
	now := time.Now().Unix()

	const (
		dm       = "966500000001@s.whatsapp.net" // in no circle
		group    = "120363000000000001@g.us"     // in no circle
		hidden   = "120363000000000002@g.us"
		archived = "120363000000000003@g.us"
		caughtUp = "120363000000000004@g.us"
		cooling  = "120363000000000005@g.us"
		news     = "120363000000000006@newsletter"
		ancient  = "120363000000000007@g.us" // only messages older than 60 days
	)
	addChat(t, st, dm, now-600)
	addChat(t, st, group, now-3600)
	addChat(t, st, hidden, now-60)
	addChat(t, st, archived, now-60)
	addChat(t, st, caughtUp, now-7200)
	addChat(t, st, cooling, now-120)
	addChat(t, st, news, now-60)
	addChat(t, st, "status@broadcast", now-60)
	addChat(t, st, ancient, now-90*86400)
	if err := st.HideChat(hidden); err != nil {
		t.Fatal(err)
	}
	if err := st.SetChatArchived(archived, true); err != nil {
		t.Fatal(err)
	}
	markExtracted(t, st, caughtUp, now-7200, now-9*3600)
	// Cooling: new messages, but read 30 minutes ago.
	markExtracted(t, st, cooling, now-7200, now-1800)

	got := dueJIDs(a)
	want := []string{dm, group}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("due = %v, want %v (newest first)", got, want)
	}

	// The per-chat stamp alone blocks a chat for one interval.
	a.markAutoRun(dm)
	if got := dueJIDs(a); len(got) != 1 || got[0] != group {
		t.Fatalf("after stamping %s, due = %v", dm, got)
	}
	// A stamp older than the interval does not block.
	st.PutSyncState(autoExtractChatLastPrefix+dm, strconv.FormatInt(now-9*3600, 10))
	if got := dueJIDs(a); len(got) != 2 {
		t.Fatalf("an old stamp still blocks: due = %v", got)
	}
	// Cooling becomes due once its run is older than the interval.
	markExtracted(t, st, cooling, now-7200, now-9*3600)
	if got := dueJIDs(a); len(got) != 3 || got[0] != cooling {
		t.Fatalf("cooling chat not due after the interval: %v", got)
	}
}

// recordingModel answers no themes, fails for some chats, and records what
// it read.
type recordingModel struct {
	mu    sync.Mutex
	fail  map[string]bool
	calls []string
	minTS map[string]int64
}

func (m *recordingModel) Name() string { return "fake:test" }

func (m *recordingModel) Extract(_ context.Context, in extract.ExtractInput) (extract.ExtractOutput, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	jid := in.Chunk.ChatJID
	m.calls = append(m.calls, jid)
	if m.minTS == nil {
		m.minTS = map[string]int64{}
	}
	for _, l := range in.Chunk.Lines {
		if v, ok := m.minTS[jid]; !ok || l.TS < v {
			m.minTS[jid] = l.TS
		}
	}
	if m.fail[jid] {
		return extract.ExtractOutput{}, errors.New("engine down")
	}
	return extract.ExtractOutput{}, nil
}

func (m *recordingModel) Judge(context.Context, extract.JudgeInput) (extract.JudgeOutput, error) {
	return extract.JudgeOutput{}, nil
}

func (m *recordingModel) CheckCompletion(context.Context, extract.CompletionInput) (extract.CompletionOutput, error) {
	return extract.CompletionOutput{}, nil
}

func (m *recordingModel) read(jid string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.calls {
		if c == jid {
			return true
		}
	}
	return false
}

// TestBackfillGoesOnAfterAFailingChat — the backfill reads a chat with no
// watermark from now - days only, and one failing chat does not stop it.
func TestBackfillGoesOnAfterAFailingChat(t *testing.T) {
	a, st := newTestAutoExtractor(t)
	s := a.s
	now := time.Now().Unix()
	const (
		bad  = "120363000000000011@g.us"
		good = "120363000000000012@g.us"
		old  = "120363000000000013@g.us"
	)
	addChat(t, st, bad, now-60)
	addChat(t, st, good, now-600)
	// 90 days ago is outside the 60-day window; 10 days ago is inside.
	addChat(t, st, old, now-90*86400, now-10*86400)

	model := &recordingModel{fail: map[string]bool{bad: true}}
	s.testExtractor = model

	jobs := s.allowedChats(now - 60*86400)
	if len(jobs) != 3 || jobs[0].JID != bad {
		t.Fatalf("jobs = %+v", jobs)
	}
	run, ctx := s.runs.Start("backfill", "60", "test")
	s.extractChats(ctx, run, jobs, nil)

	if run.Status != RunDone {
		t.Fatalf("status = %s (%s), want done", run.Status, run.Error)
	}
	if !model.read(good) || !model.read(old) {
		t.Fatalf("the chats after the failing one were not read: %v", model.calls)
	}
	if ts := model.minTS[old]; ts < now-60*86400-60 {
		t.Errorf("read a message %d days old; the window is 60 days", (now-ts)/86400)
	}
	if !strings.Contains(run.Summary, "1 failed") {
		t.Errorf("summary should count the failed chat: %q", run.Summary)
	}
	// The failing chat keeps no watermark, so the next run reads it again.
	var wm int64
	st.DB.QueryRow(`SELECT COALESCE(MAX(last_msg_ts),0) FROM chat_extraction_state WHERE chat_jid = ?`, bad).Scan(&wm)
	if wm != 0 {
		t.Errorf("the failing chat's watermark moved to %d", wm)
	}
}

// TestBackfillStopsWhenTheEngineIsDown — 3 chats in a row failing on every
// call stop the run; the 4th chat is never asked.
func TestBackfillStopsWhenTheEngineIsDown(t *testing.T) {
	a, st := newTestAutoExtractor(t)
	s := a.s
	now := time.Now().Unix()
	fail := map[string]bool{}
	jids := []string{}
	for i := 1; i <= 4; i++ {
		jid := "12036300000000002" + strconv.Itoa(i) + "@g.us"
		addChat(t, st, jid, now-int64(i)*60)
		fail[jid] = true
		jids = append(jids, jid)
	}
	model := &recordingModel{fail: fail}
	s.testExtractor = model

	run, ctx := s.runs.Start("backfill", "60", "test")
	s.extractChats(ctx, run, s.allowedChats(now-60*86400), nil)

	if run.Status != RunFailed {
		t.Fatalf("status = %s, want failed", run.Status)
	}
	if !strings.Contains(run.Error, "3 chats in a row") {
		t.Errorf("error = %q", run.Error)
	}
	if model.read(jids[3]) {
		t.Errorf("the 4th chat was read after the engine looked down")
	}
	if len(model.calls) != 3 {
		t.Errorf("calls = %d, want 3", len(model.calls))
	}
}

// TestBackfillRefusesWhileRunning — only one auto run or backfill at a time.
func TestBackfillRefusesWhileRunning(t *testing.T) {
	a, _ := newTestAutoExtractor(t)
	if !a.claim("auto") {
		t.Fatal("first claim failed")
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v2/extractions/backfill",
		strings.NewReader(`{"days":60}`))
	rec := httptest.NewRecorder()
	a.s.handleExtractionBackfill(rec, req)
	if rec.Code != 409 {
		t.Fatalf("backfill during an auto run = %d, want 409", rec.Code)
	}
	a.release()

	bad := httptest.NewRecorder()
	a.s.handleExtractionBackfill(bad, httptest.NewRequest(http.MethodPost,
		"/api/v2/extractions/backfill", strings.NewReader(`{"days":900}`)))
	if bad.Code != 400 {
		t.Fatalf("days=900 = %d, want 400", bad.Code)
	}
}

// TestChatClientEndpoint — the client chat mark can be read and changed.
func TestChatClientEndpoint(t *testing.T) {
	a, st := newTestAutoExtractor(t)
	s := a.s
	const jid = "120363000000000031@g.us"
	addChat(t, st, jid, time.Now().Unix())

	call := func(method, body string) string {
		req := httptest.NewRequest(method, "/api/v2/chats/"+jid+"/client", strings.NewReader(body))
		rec := httptest.NewRecorder()
		s.handleChatByJID(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s = %d: %s", method, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	if got := call(http.MethodGet, ""); !strings.Contains(got, `"client":false`) {
		t.Fatalf("GET before = %s", got)
	}
	if got := call(http.MethodPut, `{"client":true}`); !strings.Contains(got, `"client":true`) {
		t.Fatalf("PUT true = %s", got)
	}
	if !st.IsClientChat(jid) {
		t.Fatal("the mark was not stored")
	}
	if got := call(http.MethodPut, `{"client":false}`); !strings.Contains(got, `"client":false`) {
		t.Fatalf("PUT false = %s", got)
	}
}

// waitIdle waits until no auto run or backfill is going.
func waitIdle(t *testing.T, a *AutoExtractor) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if !a.status().Running {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the run did not end")
}

// TestTickPausesWhenTheEngineIsDown — a run that stops on "engine down"
// pauses the timer for one interval, and the dead chats keep their old
// cooldown, so they are read again once the engine is back.
func TestTickPausesWhenTheEngineIsDown(t *testing.T) {
	a, st := newTestAutoExtractor(t)
	st.PutSyncState(autoExtractEnabledKey, "1")
	now := time.Now().Unix()
	fail := map[string]bool{}
	for i := 1; i <= 4; i++ {
		jid := "12036300000000004" + strconv.Itoa(i) + "@g.us"
		addChat(t, st, jid, now-int64(i)*60)
		fail[jid] = true
	}
	model := &recordingModel{fail: fail}
	a.s.testExtractor = model

	a.tick()
	waitIdle(t, a)
	first := a.status()
	if first.LastRunID == "" {
		t.Fatal("no run was started")
	}
	if first.PausedUntil <= now {
		t.Fatalf("paused_until = %d, want a time in the future", first.PausedUntil)
	}
	for jid := range fail {
		if a.lastAutoRun(jid) != 0 {
			t.Errorf("%s got a cooldown stamp though the engine failed", jid)
		}
	}
	// While paused, a tick starts nothing.
	a.tick()
	waitIdle(t, a)
	if got := a.status().LastRunID; got != first.LastRunID {
		t.Fatalf("a run started while paused")
	}
	// Once the engine works and the pause is over, the same chats are due.
	a.mu.Lock()
	a.pausedUntil = 0
	a.mu.Unlock()
	model.mu.Lock()
	model.fail = map[string]bool{}
	model.mu.Unlock()
	if n := len(a.dueChats()); n != 4 {
		t.Fatalf("due = %d, want the 4 chats that failed", n)
	}
	a.tick()
	waitIdle(t, a)
	for jid := range fail {
		if a.lastAutoRun(jid) == 0 {
			t.Errorf("%s has no cooldown stamp after a good run", jid)
		}
	}
	if a.status().PausedUntil != 0 {
		t.Errorf("a good run must not pause the timer")
	}
}

// TestTickPausesWhenTheEngineCannotBeBuilt — an unknown engine fails the run
// at once; the same pause stops it failing on every tick.
func TestTickPausesWhenTheEngineCannotBeBuilt(t *testing.T) {
	a, st := newTestAutoExtractor(t)
	st.PutSyncState(autoExtractEnabledKey, "1")
	st.PutSyncState(settingEngine, "nope")
	a.ready = func() error { return nil }
	addChat(t, st, "120363000000000051@g.us", time.Now().Unix()-60)

	a.tick()
	waitIdle(t, a)
	if a.status().PausedUntil == 0 {
		t.Fatal("the timer was not paused after the engine could not be built")
	}
}

// TestTickSkipsWhenEngineNotReady — no run starts while the engine is not
// ready.
func TestTickSkipsWhenEngineNotReady(t *testing.T) {
	a, st := newTestAutoExtractor(t)
	st.PutSyncState(autoExtractEnabledKey, "1")
	addChat(t, st, "120363000000000061@g.us", time.Now().Unix()-60)
	a.ready = func() error { return errors.New("ollama is off") }

	a.tick()
	a.tick()
	if got := a.status().LastRunID; got != "" {
		t.Fatalf("a run started while the engine was not ready: %s", got)
	}
}

// TestStopBeforeTheRunExists — switching auto off between the claim and the
// run still cancels the run.
func TestStopBeforeTheRunExists(t *testing.T) {
	a, _ := newTestAutoExtractor(t)
	if !a.claim("auto") {
		t.Fatal("claim failed")
	}
	a.stop()
	run, ctx := a.s.runs.StartTagged("chats", "auto", "test", "auto")
	a.setCurrent(run)
	if ctx.Err() == nil {
		t.Fatal("the run was not cancelled")
	}
	a.release()

	// A backfill is never cancelled by switching auto off.
	a.claim("backfill")
	a.stop()
	run2, ctx2 := a.s.runs.StartTagged("backfill", "60", "test", "manual")
	a.setCurrent(run2)
	if ctx2.Err() != nil {
		t.Fatal("switching auto off cancelled the backfill")
	}
	a.release()
}
