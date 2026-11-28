package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"whatsapp-bridge-v2/internal/circlecls"
	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
	"whatsapp-bridge-v2/internal/extract/adapters"
)

// Choosing and driving the extraction engine.
//
// The engine is a setting rather than a build-time choice, so switching from
// the local model back to Claude is a toggle and not a deploy — which is what
// makes the switch reversible if a model upgrade goes wrong.

const (
	settingEngine = "extract_engine"
	// settingModel is the Ollama model. The name stays for old databases.
	settingModel = "extract_model"
	// settingClaudeModel is the Claude model. Each engine keeps its own model,
	// so switching engines never sends an Ollama model name to Claude.
	settingClaudeModel = "extract_claude_model"

	engineOllama = "ollama"
	engineClaude = "claude"

	// The default is local: no quota, no network, and every answer is checked
	// afterwards anyway.
	defaultEngine = engineOllama
	// Chosen by measurement, not by size. On 2026-09-19, against the
	// hand-labelled set, this model scores 0.70 precision and 0.57 recall at
	// 2.6 s per chunk, where qwen3:30b-a3b-instruct-2507 scores 0.45 and 0.35
	// at 4.0 s. It is a thinking model: the adapter sends "think": false, or
	// it answers very late. See cmd/extract-eval.
	defaultModel = "qwen3.6:35b-a3b-mtp-q4_K_M"
	// The Claude model, as a Claude Code alias, so it follows the newest
	// model of that family.
	defaultClaudeModel = "sonnet"
)

// claudeModels are the choices the settings screen offers for Claude.
var claudeModels = []string{"sonnet", "haiku", "opus"}

// currentEngine returns the engine in settings and that engine's own model.
func (s *Server) currentEngine() (engine, model string) {
	engine, _, _ = s.store.GetSyncState(settingEngine)
	if engine == "" {
		engine = defaultEngine
	}
	return engine, s.modelFor(engine)
}

// modelFor returns the saved model of one engine, or its default.
func (s *Server) modelFor(engine string) string {
	key, def := settingModel, defaultModel
	if engine == engineClaude {
		key, def = settingClaudeModel, defaultClaudeModel
	}
	if m, _, _ := s.store.GetSyncState(key); m != "" {
		return m
	}
	return def
}

// engineReady reports whether the current engine can answer now, without
// asking it a real question. The meeting timer checks this first, so an
// engine that is off costs one check, not a run full of failed calls.
func (s *Server) engineReady() error {
	if s.testExtractor != nil {
		return nil
	}
	engine, _ := s.currentEngine()
	switch engine {
	case engineOllama:
		_, err := adapters.OllamaModels(envOr("OLLAMA_URL", ""))
		return err
	case engineClaude:
		if claudeBin() == "" {
			return fmt.Errorf("claude code is not installed (set CLAUDE_BIN)")
		}
		return nil
	default:
		return fmt.Errorf("unknown extraction engine %q", engine)
	}
}

// handleExtractionEngine gets or sets which engine does the AI work, and the
// model of each engine.
// GET /api/v2/extractions/engine
// PUT /api/v2/extractions/engine {engine, model} -> same shape as GET
func (s *Server) handleExtractionEngine(w http.ResponseWriter, r *http.Request) {
	state := func() map[string]any {
		engine, model := s.currentEngine()
		out := map[string]any{
			"engine":        engine,
			"model":         model,
			"engines":       []string{engineOllama, engineClaude},
			"ollama_model":  s.modelFor(engineOllama),
			"claude_model":  s.modelFor(engineClaude),
			"claude_models": claudeModels,
			"ready":         true,
		}
		if err := s.engineReady(); err != nil {
			out["ready"] = false
			out["ready_error"] = err.Error()
		}
		return out
	}
	switch r.Method {
	case http.MethodGet:
		jsonOK(w, state())
	case http.MethodPut:
		var body struct {
			Engine string `json:"engine"`
			Model  string `json:"model"`
		}
		if err := decodeJSON(r, &body); err != nil {
			jsonError(w, 400, "invalid JSON")
			return
		}
		if body.Engine != engineOllama && body.Engine != engineClaude {
			jsonError(w, 400, "engine must be ollama or claude")
			return
		}
		if err := s.store.PutSyncState(settingEngine, body.Engine); err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		if body.Model != "" {
			key := settingModel
			if body.Engine == engineClaude {
				key = settingClaudeModel
			}
			if err := s.store.PutSyncState(key, body.Model); err != nil {
				jsonError(w, 500, err.Error())
				return
			}
		}
		jsonOK(w, state())
	default:
		methodNotAllowed(w)
	}
}

// extractorFor builds the engine named in settings, unless the caller asked
// for something else.
func (s *Server) extractorFor(engine, model string) (extract.Extractor, error) {
	if s.testExtractor != nil {
		return s.testExtractor, nil
	}
	if engine == "" {
		engine, _ = s.currentEngine()
	}
	if model == "" {
		model = s.modelFor(engine)
	}

	switch engine {
	case engineOllama:
		return adapters.NewOllama(envOr("OLLAMA_URL", ""), model), nil
	case engineClaude:
		// The sidecar is spawned by the API layer, which knows where the
		// scripts and binaries live; the adapter only needs a way to call it.
		runner := func(ctx context.Context, stdin, script string, args ...string) (string, error) {
			return s.runAgentTracked(ctx, 5*time.Minute, stdin, nil, script, args...)
		}
		return adapters.NewClaude(runner, model), nil
	default:
		return nil, fmt.Errorf("unknown extraction engine %q", engine)
	}
}

// circleClassifier is the AI that files a new task into a circle when the
// sure rules say nothing (Claude haiku, through the sidecar). Tests that
// set testExtractor get none, so no test ever spawns a model.
func (s *Server) circleClassifier() circlecls.Classifier {
	if s.testExtractor != nil {
		return nil
	}
	runner := func(ctx context.Context, stdin, script string, args ...string) (string, error) {
		return s.runAgentTracked(ctx, 2*time.Minute, stdin, nil, script, args...)
	}
	return circlecls.NewClaude(runner, "")
}

// extractLocation is the timezone dates are resolved in. Every "الخميس" in
// these chats means a Thursday here, not in UTC.
func extractLocation() *time.Location {
	if loc, err := time.LoadLocation("Asia/Riyadh"); err == nil {
		return loc
	}
	return time.UTC
}

// runExtraction drives the engine over one chat and reports through the run,
// so the UI sees the same kind of progress the old sidecar produced.
func (s *Server) runExtraction(ctx context.Context, run *Run, chatJID string, since int64) {
	run.SetRunning()

	ex, err := s.extractorFor("", "")
	if err != nil {
		run.Finish(RunFailed, "", "", 0, err.Error())
		return
	}

	res, err := extract.Run(ctx,
		extract.Deps{Store: s.store, Extractor: ex, Loc: extractLocation(), Circles: s.circleClassifier()},
		extract.RunSpec{ChatJID: chatJID, Since: since, RunID: run.ID},
		func(msg string) { run.AddEvent(RunEvent{Kind: "info", Text: msg}) })
	if err != nil {
		run.Finish(RunFailed, "", "", 0, err.Error())
		return
	}

	run.Finish(RunDone, "", summarise(ex.Name(), res), res.Verified, "")
}

// runCircleExtraction walks every live chat in a circle, sharing one engine.
func (s *Server) runCircleExtraction(ctx context.Context, run *Run, circleID int64) {
	run.SetRunning()

	ex, err := s.extractorFor("", "")
	if err != nil {
		run.Finish(RunFailed, "", "", 0, err.Error())
		return
	}

	// FlattenCircleChats already drops hidden, archived and deleted chats.
	jids, err := s.store.FlattenCircleChats(circleID)
	if err != nil {
		run.Finish(RunFailed, "", "", 0, err.Error())
		return
	}

	deps := extract.Deps{Store: s.store, Extractor: ex, Loc: extractLocation(), Circles: s.circleClassifier()}
	total := extract.Result{Rejections: map[extract.RejectReason]int{}}
	for _, jid := range jids {
		if ctx.Err() != nil {
			run.Finish(RunCancelled, "", summarise(ex.Name(), total), total.Verified, "")
			return
		}
		name := chatLabel(s.store, jid)
		run.AddEvent(RunEvent{Kind: "info", Text: "reading " + name})

		res, err := extract.Run(ctx, deps,
			extract.RunSpec{ChatJID: jid, RunID: run.ID},
			func(msg string) { run.AddEvent(RunEvent{Kind: "info", Text: name + ": " + msg}) })
		if err != nil {
			// One unreadable chat should not end a circle run.
			run.AddEvent(RunEvent{Kind: "info", Text: name + " skipped: " + err.Error()})
			continue
		}
		addTotals(&total, res)
	}
	run.Finish(RunDone, "", summarise(ex.Name(), total), total.Verified, "")
}

func summarise(engine string, r extract.Result) string {
	// Proposed = kept + dropped + deduped. Leaving the last one out made the
	// line look like it had lost count.
	deduped := r.Rejections["duplicate"] + r.Rejections["same_work"]
	// The numbers count themes (one theme = one task with grouped items).
	out := fmt.Sprintf("%s: %d theme(s) proposed, %d kept, %d dropped across %d chunk(s)",
		engine, r.Proposed, r.Verified, r.Rejected, r.Chunks)
	if deduped > 0 {
		out += fmt.Sprintf("; %d already said elsewhere", deduped)
	}
	if r.Completions > 0 {
		out += fmt.Sprintf("; %d marked done", r.Completions)
	}
	if r.Skipped > 0 {
		out += fmt.Sprintf("; %d chunk(s) had nothing in them", r.Skipped)
	}
	return out
}

func chatLabel(store *db.Store, jid string) string {
	var name string
	store.DB.QueryRow(`
		SELECT COALESCE(NULLIF(g.name,''), NULLIF(ct.name,''), NULLIF(ct.push_name,''), ch.jid)
		FROM chats ch
		LEFT JOIN groups g ON g.jid = ch.jid
		LEFT JOIN contacts ct ON (ct.jid = ch.jid OR ct.lid = ch.jid)
		WHERE ch.jid = ?`, jid).Scan(&name)
	if name == "" {
		return jid
	}
	return name
}

// handleExtractionStats reports what the engine has been doing: how long calls
// take, how much it proposes, and how much of that survives checking.
//
// GET /api/v2/extractions/stats?days=7
func (s *Server) handleExtractionStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			days = n
		}
	}
	since := time.Now().AddDate(0, 0, -days).Unix()

	type engineStat struct {
		Engine    string  `json:"engine"`
		Calls     int     `json:"calls"`
		Proposed  int     `json:"proposed"`
		Verified  int     `json:"verified"`
		Rejected  int     `json:"rejected"`
		MedianMS  int     `json:"median_ms"`
		Precision float64 `json:"precision"`
	}

	rows, err := s.store.DB.Query(`
		SELECT engine, COUNT(*), COALESCE(SUM(proposed),0), COALESCE(SUM(verified),0),
		       COALESCE(SUM(rejected),0), COALESCE(AVG(latency_ms),0)
		FROM extraction_calls WHERE created_at >= ? GROUP BY engine`, since)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	defer rows.Close()
	engines := []engineStat{}
	for rows.Next() {
		var e engineStat
		var avg float64
		if rows.Scan(&e.Engine, &e.Calls, &e.Proposed, &e.Verified, &e.Rejected, &avg) != nil {
			continue
		}
		e.MedianMS = int(avg)
		if e.Proposed > 0 {
			e.Precision = float64(e.Verified) / float64(e.Proposed)
		}
		engines = append(engines, e)
	}

	// Why proposals were dropped. This is the number to watch: bad_quote
	// climbing means a model has started inventing.
	reasons := map[string]int{}
	if rr, err := s.store.DB.Query(`SELECT reason, COUNT(*) FROM extraction_rejections
		WHERE created_at >= ? GROUP BY reason`, since); err == nil {
		for rr.Next() {
			var reason string
			var n int
			if rr.Scan(&reason, &n) == nil {
				reasons[reason] = n
			}
		}
		rr.Close()
	}

	engine, model := s.currentEngine()

	jsonOK(w, map[string]any{
		"days": days, "engines": engines, "rejections": reasons,
		"current": map[string]string{"engine": engine, "model": model},
	})
}

// handleExtractionModels lists what the local engine can run, so the settings
// screen offers real choices instead of a text box.
// GET /api/v2/extractions/models
func (s *Server) handleExtractionModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	names, err := adapters.OllamaModels(envOr("OLLAMA_URL", ""))
	if err != nil {
		// Not an error worth failing on: Ollama may simply not be running,
		// and the screen should say so rather than break.
		jsonOK(w, map[string]any{"models": []string{}, "error": err.Error()})
		return
	}
	jsonOK(w, map[string]any{"models": names})
}
