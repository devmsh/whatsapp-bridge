// Command recheck-completions closes open tasks that a chat already reported
// done, in messages an earlier run read but never checked (see
// internal/extract/recheck.go). It runs only the completion check: no new
// tasks, and no watermark moves.
//
//	go run ./cmd/recheck-completions              plan only: chats, tasks, chunks
//	go run ./cmd/recheck-completions -ask         ask the model, close nothing
//	go run ./cmd/recheck-completions -ask -apply  ask the model and close tasks
//
// A completion the model is not sure of (confidence 0.5 to 0.8) closes
// nothing: it is listed as "maybe", and -apply saves it as a "Maybe done"
// mark the user settles with one click.
//
// The model is the Claude sidecar (agent/extract-chunk.mjs), with the
// subscription login, like the bridge's Claude engine.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
	"whatsapp-bridge-v2/internal/extract/adapters"
)

func main() {
	dbPath := flag.String("db", "store/messages.db", "the bridge database")
	ask := flag.Bool("ask", false, "ask the model about each chunk")
	apply := flag.Bool("apply", false, "close the tasks found (needs -ask for model answers)")
	only := flag.String("chat", "", "only this chat JID")
	maxChunks := flag.Int("max-chunks", 40, "most model calls per chat (cost cap; chunks with a sent file or image go first, then done words)")
	model := flag.String("model", "sonnet", "Claude model alias")
	listOut := flag.String("out", "", "write the tasks found to this file (task, chat, message)")
	listIn := flag.String("apply-list", "", "close the tasks in this file (from -out), with no model calls")
	flag.Parse()

	st, err := db.NewStore(*dbPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open db:", err)
		os.Exit(1)
	}
	defer st.Close()

	if *listIn != "" {
		applyList(st, *listIn)
		return
	}
	var out *os.File
	if *listOut != "" {
		if out, err = os.Create(*listOut); err != nil {
			fmt.Fprintln(os.Stderr, "out:", err)
			os.Exit(1)
		}
		defer out.Close()
	}

	chats := []string{*only}
	if *only == "" {
		chats = candidateChats(st)
	}
	loc, _ := time.LoadLocation("Asia/Riyadh")
	if loc == nil {
		loc = time.UTC
	}
	var ex extract.Extractor = noModel{}
	if *ask {
		ex = adapters.NewClaude(sidecar, *model)
	}
	d := extract.Deps{Store: st, Extractor: ex, Loc: loc, DryRun: !*apply}

	totalChunks, totalAsked, totalClosed, totalErrors, totalMaybe := 0, 0, 0, 0, 0
	for _, chat := range chats {
		res, err := extract.RecheckCompletions(context.Background(), d, chat, *maxChunks)
		if err != nil {
			fmt.Printf("%s: error: %v\n", chat, err)
			continue
		}
		if res.Open == 0 {
			continue
		}
		totalChunks += res.Chunks
		totalAsked += res.Asked
		fmt.Printf("%s: %d open, %d chunks, %d asked, %d done, %d maybe\n", chat, res.Open, res.Chunks, res.Asked,
			len(res.Completions), len(res.MaybeDone))
		if res.Errors > 0 {
			totalErrors += res.Errors
			fmt.Printf("   %d model call(s) failed, last: %s\n", res.Errors, oneLine(res.LastError))
		}
		for _, c := range res.Completions {
			totalClosed++
			var title string
			st.DB.QueryRow(`SELECT title FROM tasks WHERE id = ?`, c.TaskID).Scan(&title)
			fmt.Printf("   task %d %q <- %q\n", c.TaskID, title, oneLine(c.Evidence))
			if out != nil {
				fmt.Fprintf(out, "%d\t%s\t%s\t%s\t%s\n", c.TaskID, chat, strings.TrimPrefix(c.EvidenceID, "#"),
					oneLine(title), oneLine(c.Evidence))
			}
		}
		for _, c := range res.MaybeDone {
			totalMaybe++
			var title string
			st.DB.QueryRow(`SELECT title FROM tasks WHERE id = ?`, c.TaskID).Scan(&title)
			fmt.Printf("   maybe task %d %q (%.2f) <- %s %q\n", c.TaskID, title, c.Confidence,
				strings.TrimPrefix(c.EvidenceID, "#"), oneLine(c.Evidence))
		}
	}
	verb := "would close"
	if *apply {
		verb = "closed"
	}
	fmt.Printf("\n%d chats, %d chunks, %d model calls (%d failed), %s %d task(s), %d maybe done\n", len(chats), totalChunks, totalAsked, totalErrors, verb, totalClosed, totalMaybe)
}

// candidateChats are every chat that may hold news about an open task.
func candidateChats(st *db.Store) []string {
	rows, err := st.DB.Query(`
		SELECT DISTINCT chat FROM (
		  SELECT origin_chat_jid AS chat FROM tasks
		   WHERE status != 'done' AND review_status != 'rejected' AND origin_chat_jid != ''
		  UNION SELECT tm.chat_jid FROM task_messages tm JOIN tasks t ON t.id = tm.task_id
		   WHERE t.status != 'done' AND t.review_status != 'rejected'
		  UNION SELECT cm.member_ref FROM circle_members cm
		   JOIN task_circles tc ON tc.circle_id = cm.circle_id
		   JOIN tasks t ON t.id = tc.task_id
		   WHERE cm.member_type IN ('group','contact')
		     AND t.status != 'done' AND t.review_status != 'rejected'
		  -- Groups I am in: a task is watched in a group that also holds its
		  -- other person (see openTasks). Groups with no such task cost nothing.
		  -- Me by phone or by LID: some rows carry only the LID.
		  UNION SELECT group_jid FROM group_participants
		   WHERE group_jid LIKE '%@g.us' AND (
		     (phone != '' AND phone =
		       (SELECT substr(value, 1, instr(value || '@', '@') - 1) FROM sync_state WHERE key = 'own_jid'))
		     OR (lid != '' AND lid IN
		       (SELECT substr(c.lid, 1, instr(c.lid || '@', '@') - 1) FROM contacts c
		         WHERE c.jid = (SELECT value FROM sync_state WHERE key = 'own_jid') AND c.lid != ''))))`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if rows.Scan(&c) == nil && c != "" {
			out = append(out, c)
		}
	}
	return out
}

// sidecar runs agent/<script> like the bridge does, with the subscription
// login (no API key).
func sidecar(ctx context.Context, stdin, script string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cwd, _ := os.Getwd()
	cmd := exec.CommandContext(ctx, "node", append([]string{filepath.Join(cwd, "agent", script)}, args...)...)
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
	if bin := claudeBin(); bin != "" {
		cmd.Env = append(cmd.Env, "CLAUDE_BIN="+bin)
	}
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// noModel answers nothing: the plan and the code rule only.
type noModel struct{}

func (noModel) Name() string { return "none" }
func (noModel) Extract(context.Context, extract.ExtractInput) (extract.ExtractOutput, error) {
	return extract.ExtractOutput{}, nil
}
func (noModel) Judge(context.Context, extract.JudgeInput) (extract.JudgeOutput, error) {
	return extract.JudgeOutput{}, nil
}
func (noModel) CheckCompletion(context.Context, extract.CompletionInput) (extract.CompletionOutput, error) {
	return extract.CompletionOutput{}, nil
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return s
}

// claudeBin finds the Claude Code installed on this Mac, like the bridge.
func claudeBin() string {
	if v := os.Getenv("CLAUDE_BIN"); v != "" {
		return v
	}
	if p, err := exec.LookPath("claude"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".local", "bin", "claude")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// applyList closes the tasks listed by an earlier -out run. Each line is
// task id, chat, message id (then the title and the words, for a person to
// read). A task already done is left alone.
func applyList(st *db.Store, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "apply-list:", err)
		os.Exit(1)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 3 {
			continue
		}
		var id int64
		fmt.Sscan(f[0], &id)
		var status string
		st.DB.QueryRow(`SELECT status FROM tasks WHERE id = ?`, id).Scan(&status)
		if id == 0 || status == "" || status == "done" {
			continue
		}
		if err := st.LinkTaskMessage(id, f[1], f[2], "completion"); err != nil {
			fmt.Printf("task %d: %v\n", id, err)
			continue
		}
		n++
		fmt.Printf("closed task %d\n", id)
	}
	fmt.Printf("%d task(s) closed\n", n)
}
