package extract

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"whatsapp-bridge-v2/internal/db"
)

// Rechecking old messages for completions.
//
// Before the fix of 28 Nov 2026, a task made during a run was never checked
// against the later messages of that run, and the watermark moved past them.
// So a task could be reported done in the chat and still be open. This reads
// a chat again, from the oldest open task's first message, and runs ONLY the
// completion check: no themes, no new tasks, and the watermark stays where it
// is.

// RecheckResult says what one chat's recheck did.
type RecheckResult struct {
	ChatJID     string
	Open        int
	Chunks      int
	Asked       int // chunks the model was asked about
	Errors      int // model calls that failed
	LastError   string
	Completions []ProposedCompletion
}

// RecheckPlan is the open tasks of a chat and where the recheck starts.
func RecheckPlan(store *db.Store, chatJID string) ([]OpenTask, int64) {
	open, since, _ := recheckPlan(store, chatJID)
	return open, since
}

// recheckPlan also gives each task's start, so a message from before the
// task was asked can never close it.
func recheckPlan(store *db.Store, chatJID string) ([]OpenTask, int64, map[int64]int64) {
	open := openTasks(store, chatJID)
	starts := map[int64]int64{}
	var since int64
	for _, t := range open {
		var ts int64
		store.DB.QueryRow(`SELECT COALESCE(MIN(m.timestamp), 0) FROM messages m
			WHERE m.id = ? AND m.chat_jid = ?`, t.OriginMessageID, t.OriginChatJID).Scan(&ts)
		if ts == 0 {
			store.DB.QueryRow(`SELECT COALESCE(created_at, 0) FROM tasks WHERE id = ?`, t.ID).Scan(&ts)
		}
		starts[t.ID] = ts
		if ts > 0 && (since == 0 || ts < since) {
			since = ts
		}
	}
	return open, since, starts
}

// afterStart says the evidence message came after the task was asked.
func afterStart(chunk Chunk, c ProposedCompletion, starts map[int64]int64) bool {
	id := trimHash(c.EvidenceID)
	for _, l := range chunk.Lines {
		if l.MessageID == id {
			return l.TS > starts[c.TaskID]
		}
	}
	return false
}

// RecheckCompletions reads chatJID from since to now and closes the open
// tasks the chat says are done. With d.DryRun it closes nothing and only
// reports. maxChunks > 0 stops after that many model calls, as a cost cap.
func RecheckCompletions(ctx context.Context, d Deps, chatJID string, maxChunks int) (RecheckResult, error) {
	res := RecheckResult{ChatJID: chatJID}
	open, since, starts := recheckPlan(d.Store, chatJID)
	res.Open = len(open)
	if len(open) == 0 || since == 0 {
		return res, nil
	}
	lines, err := FetchLines(d.Store, chatJID, since-1, time.Now().Unix())
	if err != nil {
		return res, fmt.Errorf("fetch: %w", err)
	}
	// Only the lines that could close a task: replies to a task's messages,
	// lines with a done word, and sent files or links. A sent file has no
	// done word, so the line just after it from the same person goes too:
	// it often says what the file is ("اعطيها مراجعة"). The task's own
	// messages go too, so the model can match a file to what was asked;
	// they come before the task's start, so they never close it.
	taskMsg := map[string]bool{}
	for _, t := range open {
		taskMsg[t.OriginMessageID] = true
		for _, m := range t.MessageIDs {
			taskMsg[m] = true
		}
	}
	// Links are common; one counts only when a task's owner sent it.
	ownerIsMe, owners := false, map[string]bool{}
	for _, t := range open {
		if t.OwnerIsMe {
			ownerIsMe = true
		} else if t.AssigneeJID != "" {
			owners[partyDigits(t.AssigneeJID)] = true
		}
	}
	sends := func(l Line) bool {
		if l.MediaType == "document" {
			return !l.Context
		}
		return mayDeliver(l) && ((l.FromMe && ownerIsMe) || (!l.FromMe && owners[partyDigits(l.SenderJID)]))
	}
	var picked []Line
	for i, l := range lines {
		after := i > 0 && sends(lines[i-1]) && lines[i-1].SenderJID == l.SenderJID &&
			l.TS-lines[i-1].TS <= 120
		if (l.ReplyTo != "" && taskMsg[l.ReplyTo]) || taskMsg[l.MessageID] ||
			mayReportDone(l) || sends(l) || after {
			picked = append(picked, l)
		}
	}
	chunks := Split(picked, chatJID, DefaultChunkOptions(d.Loc))
	res.Chunks = len(chunks)
	closed := map[int64]bool{}
	remaining := func() []OpenTask {
		var o []OpenTask
		for _, t := range open {
			if !closed[t.ID] {
				o = append(o, t)
			}
		}
		return o
	}
	for _, chunk := range chunks {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		still := remaining()
		if len(still) == 0 {
			break
		}
		for _, c := range DoneReplies(chunk.Lines, still) {
			if !afterStart(chunk, c, starts) {
				continue
			}
			closed[c.TaskID] = true
			res.Completions = append(res.Completions, c)
			if !d.DryRun {
				completeTask(d.Store, c, chatJID)
			}
		}
		still = remaining()
		if len(still) == 0 {
			break
		}
		if maxChunks > 0 && res.Asked >= maxChunks {
			continue
		}
		res.Asked++
		out, err := d.Extractor.CheckCompletion(ctx, CompletionInput{Chunk: chunk, Open: still})
		if err != nil {
			res.Errors++
			res.LastError = err.Error()
			continue
		}
		for _, c := range out.Completions {
			if closed[c.TaskID] || !verifyCompletion(chunk, c, still) || !afterStart(chunk, c, starts) {
				continue
			}
			closed[c.TaskID] = true
			res.Completions = append(res.Completions, c)
			if !d.DryRun {
				completeTask(d.Store, c, chatJID)
			}
		}
	}
	return res, nil
}

// Words that could report work finished, matched on whole words: exact
// words, and stems that may carry an ending ("خلصت", "خلصناه", "finished").
// A leading و or ف ("وخلصت") is ignored. A recheck reads weeks of messages,
// and sending the model only these lines is what keeps it to minutes.
var doneExact = map[string]bool{
	"تم": true, "تمت": true, "done": true, "sent": true, "ready": true, "paid": true,
}
var doneStems = []string{
	"خلص", "انجز", "أنجز", "سلمت", "سلمنا", "ارسلت", "أرسلت", "بعتت", "بعثت", "رفعت",
	"جاهز", "اكتمل", "انتهيت", "حولت", "دفعت", "finish", "complet", "deliver", "submit", "upload",
}

// mayReportDone says a line could report work finished.
func mayReportDone(l Line) bool {
	t := normalise(l.Text)
	for _, s := range doneSigns {
		if strings.Contains(t, s) {
			return true
		}
	}
	for _, w := range strings.FieldsFunc(t, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r))
	}) {
		for _, x := range []string{w, strings.TrimPrefix(strings.TrimPrefix(w, "و"), "ف")} {
			if doneExact[x] {
				return true
			}
			for _, st := range doneStems {
				if strings.HasPrefix(x, st) {
					return true
				}
			}
		}
	}
	return false
}

// mayDeliver says a line sends something: a document, or a link. Sending
// the file a task is about is often the only sign the work is done; nobody
// writes "تم". The model decides if the file is the task's work.
func mayDeliver(l Line) bool {
	if l.Context {
		return false
	}
	if l.MediaType == "document" {
		return true
	}
	t := strings.ToLower(l.Text)
	return strings.Contains(t, "http://") || strings.Contains(t, "https://")
}

// hasDelivery says a chunk holds a sent file, or the line just after one
// from the same person: something that could finish a task with no done
// word.
func hasDelivery(c Chunk) bool {
	for i, l := range c.Lines {
		if l.Context {
			continue
		}
		if l.MediaType == "document" {
			return true
		}
		if i > 0 && c.Lines[i-1].MediaType == "document" && c.Lines[i-1].SenderJID == l.SenderJID {
			return true
		}
	}
	return false
}
