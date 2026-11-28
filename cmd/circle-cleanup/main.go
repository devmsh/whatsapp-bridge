// Command circle-cleanup moves old circle data to the new circle model.
//
// It does two things:
//
//	(a) removes the contact members that were added automatically with a
//	    group (source 'auto'). Which circle a person is in is now computed
//	    from the groups, so these rows only add noise.
//	(b) recomputes task_circles for open tasks with the new rule (group chat
//	    → its circle; DM of a person fully in one circle → that circle; else
//	    the AI classifier with -ask, else unclassified). Manual links stay.
//
// It is a dry run by default: it prints what it would do and changes
// nothing. The dry run (and -home) never opens the database for writing: it
// takes a snapshot to a temp file (read-only connection, VACUUM INTO) and
// works on that, so the startup migrations and the model-call log of -ask
// land in the snapshot. -apply writes everything in one transaction. It never runs on its
// own: run it after the user has approved the list.
//
//	go run ./cmd/circle-cleanup -db store/messages.db              # dry run
//	go run ./cmd/circle-cleanup -db copy.db -ask -max-ask 40       # with AI answers
//	go run ./cmd/circle-cleanup -db store/messages.db -apply       # do it
//	go run ./cmd/circle-cleanup -db copy.db -home 3,2,9            # home counts
package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"whatsapp-bridge-v2/internal/circlecls"
	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/llmlog"

	_ "github.com/mattn/go-sqlite3"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "circle-cleanup:", err)
		os.Exit(1)
	}
}

func run(args []string, w io.Writer) error {
	fs := flag.NewFlagSet("circle-cleanup", flag.ContinueOnError)
	dbPath := fs.String("db", "store/messages.db", "the bridge database")
	apply := fs.Bool("apply", false, "write the changes (one transaction); default is a dry run")
	ask := fs.Bool("ask", false, "ask the AI classifier for tasks the sure rules cannot place (costs model calls)")
	maxAsk := fs.Int("max-ask", 40, "most classifier calls (cost cap)")
	model := fs.String("model", circlecls.DefaultModel, "Claude model alias for the classifier")
	out := fs.String("out", "", "write the full plan as JSON to this file")
	home := fs.String("home", "", "print the circle home counts for these circle ids (comma list) and stop")
	if err := fs.Parse(args); err != nil {
		return err
	}

	path := *dbPath
	if !*apply {
		snap, cleanup, err := snapshotDB(*dbPath)
		if err != nil {
			return err
		}
		defer cleanup()
		path = snap
	}
	st, err := db.NewStore(path)
	if err != nil {
		return err
	}
	defer st.Close()

	if *home != "" {
		printHome(w, st, *home)
		return nil
	}

	m, err := st.LoadCircleModel()
	if err != nil {
		return err
	}
	name := func(id int64) string { return m.Circles[id].Name }

	// People.
	fully, shared, manualOnly := 0, 0, 0
	for _, p := range m.People() {
		switch {
		case len(p.Manual) > 0:
			manualOnly++
			fully++
		case len(p.Home) > 0:
			fully++
		case p.Shared():
			shared++
		}
	}
	man, auto := st.ContactSourceCounts()
	fmt.Fprintf(w, "people: %d fully in one circle (%d of them by hand), %d shared\n", fully, manualOnly, shared)
	fmt.Fprintf(w, "contact members: %d manual, %d auto\n", man, auto)

	// (a) auto contacts.
	autos, err := st.AutoContacts(m)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "\n(a) remove %d auto contact members\n", len(autos))
	for _, a := range autos {
		cs := []string{}
		for _, c := range a.Computed {
			cs = append(cs, name(c))
		}
		fmt.Fprintf(w, "  - %-28s from %-22s now: %s [groups in: %s]\n",
			trim(st.PersonName(a.Ref), 28), name(a.CircleID), a.Why, strings.Join(cs, ", "))
	}

	// (b) open tasks.
	rows, err := st.DB.Query(`SELECT id FROM tasks WHERE status IN ('open','in_progress') AND review_status != 'rejected' ORDER BY id`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	var cls circlecls.Classifier
	if *ask {
		cls = circlecls.NewClaude(sidecar, *model)
		llmlog.SetSink(st) // log the calls like every other model call
	}
	before, after := map[int64]int{}, map[int64]int{}
	rules := map[string]int{}
	asked := 0
	type planRow struct {
		Decision circlecls.Decision  `json:"decision"`
		Title    string              `json:"title"`
		Chat     string              `json:"chat"`
		Before   []db.TaskCircleLink `json:"before"`
		Manual   []int64             `json:"manual"`
	}
	plan := []planRow{}
	ctx := context.Background()
	for _, id := range ids {
		t, err := st.GetTask(id)
		if err != nil || t == nil {
			continue
		}
		manual := []int64{}
		for _, l := range t.CircleLinks {
			before[l.CircleID]++
			if l.Source == db.LinkManual {
				manual = append(manual, l.CircleID)
			}
		}
		d := circlecls.Decide(st, m, t)
		if d.Rule == circlecls.RuleAsk && cls != nil && asked < *maxAsk {
			asked++
			circlecls.Ask(ctx, cls, &d)
		}
		rules[d.Rule]++
		got := map[int64]bool{}
		for _, c := range manual {
			got[c] = true
		}
		if d.Rule == circlecls.RuleError {
			for _, l := range t.CircleLinks {
				got[l.CircleID] = true // a failed call keeps what is there
			}
		}
		for _, l := range d.Links {
			got[l.CircleID] = true
		}
		for c := range got {
			after[c]++
		}
		plan = append(plan, planRow{Decision: d, Title: t.Title, Chat: t.ChatName, Before: t.CircleLinks, Manual: manual})
	}

	fmt.Fprintf(w, "\n(b) %d open tasks; rules: %s\n", len(ids), fmtRules(rules))
	all := map[int64]bool{}
	for c := range before {
		all[c] = true
	}
	for c := range after {
		all[c] = true
	}
	cids := []int64{}
	for c := range all {
		cids = append(cids, c)
	}
	sort.Slice(cids, func(i, j int) bool {
		return before[cids[i]] > before[cids[j]] || (before[cids[i]] == before[cids[j]] && cids[i] < cids[j])
	})
	fmt.Fprintln(w, "  circle                       before  after  (direct links, no roll-up)")
	for _, c := range cids {
		fmt.Fprintf(w, "  %-28s %6d %6d\n", trim(name(c), 28), before[c], after[c])
	}
	if asked > 0 {
		fmt.Fprintf(w, "\nAI answers (%d calls):\n", asked)
		for _, p := range plan {
			if p.Decision.Answer == nil && p.Decision.Rule != circlecls.RuleError {
				continue
			}
			a := p.Decision.Answer
			if a == nil {
				fmt.Fprintf(w, "  #%d %s — error: %s\n", p.Decision.TaskID, trim(p.Title, 60), p.Decision.Err)
				continue
			}
			cands := []string{}
			for _, c := range p.Decision.Input.Candidates {
				cands = append(cands, c.Name)
			}
			cs := "all circles"
			if p.Decision.Input.Shared {
				cs = strings.Join(cands, ", ")
			}
			fmt.Fprintf(w, "  #%d [%s] %s | chat: %s | candidates: %s\n     -> %s (%.2f) %s: %s\n",
				p.Decision.TaskID, p.Decision.Rule, trim(p.Title, 70), trim(p.Chat, 30), cs,
				orNone(name(a.CircleID)), a.Confidence, p.Decision.Rule, a.Reason)
		}
	}

	if *out != "" {
		b, _ := json.MarshalIndent(map[string]any{"auto_contacts": autos, "tasks": plan}, "", "  ")
		if err := os.WriteFile(*out, b, 0o644); err != nil {
			return err
		}
		fmt.Fprintln(w, "\nplan written to", *out)
	}

	if !*apply {
		fmt.Fprintln(w, "\ndry run: nothing changed (use -apply to write)")
		return nil
	}
	tx, err := st.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, a := range autos {
		if _, err := tx.Exec(`DELETE FROM circle_members WHERE circle_id = ? AND member_type = 'contact'
			AND member_ref = ? AND source = 'auto'`, a.CircleID, a.Ref); err != nil {
			return err
		}
	}
	for _, p := range plan {
		if p.Decision.Rule == circlecls.RuleError {
			continue
		}
		if err := db.SetTaskCircleLinks(tx, p.Decision.TaskID, p.Decision.Links); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	fmt.Fprintf(w, "\napplied: %d auto contacts removed, %d tasks recomputed\n", len(autos), len(plan))
	return nil
}

// snapshotDB copies the database at path to a temp file through a read-only
// connection, so path itself is never written. cleanup removes the copy.
func snapshotDB(path string) (string, func(), error) {
	if _, err := os.Stat(path); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp("", "circle-cleanup-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	src, err := sql.Open("sqlite3", "file:"+path+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		cleanup()
		return "", nil, err
	}
	defer src.Close()
	out := filepath.Join(dir, "snapshot.db")
	if _, err := src.Exec(`VACUUM INTO ?`, out); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("snapshot: %w", err)
	}
	return out, cleanup, nil
}

func printHome(w io.Writer, st *db.Store, list string) {
	for _, part := range strings.Split(list, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil {
			continue
		}
		hidden := st.HiddenChatForms()
		touched := st.TasksTouchingChats(hidden)
		h, err := st.CircleHome(id, db.HomeOptions{
			Subs:     true,
			KeepTask: func(tid int64, _ string) bool { return !touched[tid] },
			HideChat: func(j string) bool { return hidden[j] },
		})
		if err != nil || h == nil {
			fmt.Fprintf(w, "circle %d: %v\n", id, err)
			continue
		}
		dg := "none"
		if h.Digest != nil {
			dg = strconv.Itoa(h.Digest.AgeDays) + " days old"
		}
		c := h.Counts
		fmt.Fprintf(w, "%s (%d): needs_you %d, open tasks %d (on me %d, asked by me %d, team %d), maybe done %d, "+
			"meetings next 14d %d (recent %d, no time %d), chats active %d / quiet %d, people fully in %d / shared %d, "+
			"sub-circles %d, digest %s, stale %v\n",
			h.Circle.Name, id, c.NeedsYou, c.OpenTasks.Total, c.OpenTasks.OnMe, c.OpenTasks.AskedByMe,
			c.OpenTasks.TeamClient, c.MaybeDone, c.MeetingsNext14d, len(h.Meetings.Recent), len(h.Meetings.NoTime),
			len(h.Chats.Active), len(h.Chats.Quiet), len(h.People.FullyIn), len(h.People.Shared),
			len(h.Children), dg, h.Stale)
	}
}

func fmtRules(r map[string]int) string {
	keys := []string{}
	for k := range r {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := []string{}
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", k, r[k]))
	}
	return strings.Join(parts, ", ")
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func trim(s string, n int) string {
	r := []rune(strings.ReplaceAll(s, "\n", " "))
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return string(r)
}

// sidecar runs agent/<script> like the bridge does, with the subscription
// login (no API key). AGENT_DIR picks the agent folder (default ./agent).
func sidecar(ctx context.Context, stdin, script string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cwd, _ := os.Getwd()
	dir := os.Getenv("AGENT_DIR")
	if dir == "" {
		dir = filepath.Join(cwd, "agent")
	}
	cmd := exec.CommandContext(ctx, "node", append([]string{filepath.Join(dir, script)}, args...)...)
	cmd.Dir = cwd
	for _, kv := range os.Environ() {
		// No API key (the subscription login is used), and none of the
		// variables of a Claude Code session this may be started from.
		if strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") || strings.HasPrefix(kv, "CLAUDECODE") ||
			strings.HasPrefix(kv, "CLAUDE_CODE_") {
			continue
		}
		cmd.Env = append(cmd.Env, kv)
	}
	if os.Getenv("CLAUDE_BIN") == "" {
		if home, err := os.UserHomeDir(); err == nil {
			if p := filepath.Join(home, ".local", "bin", "claude"); fileExists(p) {
				cmd.Env = append(cmd.Env, "CLAUDE_BIN="+p)
			}
		}
	}
	cmd.Stdin = strings.NewReader(stdin)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	if err := cmd.Run(); err != nil {
		return o.String(), fmt.Errorf("%v: %s", err, strings.TrimSpace(e.String()))
	}
	return o.String(), nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
