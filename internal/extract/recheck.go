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
	// MaybeDone are the completions the model was not sure of (0.5 to 0.8):
	// with !DryRun each one is saved as a "Maybe done" mark. A message the
	// user dismissed for a task is left out.
	MaybeDone []ProposedCompletion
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
	// lines with a done word, and sent files, images or links. A sent file
	// has no done word, so the next lines from the same person go too: they
	// often say what the file is ("اعطيها مراجعة"). The task's own
	// messages go too, so the model can match a file to what was asked;
	// they come before the task's start, so they never close it.
	taskMsg := map[string]bool{}
	for _, t := range open {
		taskMsg[t.OriginMessageID] = true
		for _, m := range t.MessageIDs {
			taskMsg[m] = true
		}
	}
	// Links and images are common; one counts only when a person of an open
	// task sent it: its owner, or the one who asked (he may do the work
	// himself and send a screenshot of it). Documents always count.
	parties := func(l Line) bool {
		for _, t := range open {
			if isParty(t, l) {
				return true
			}
		}
		return false
	}
	sends := func(l Line) bool {
		if l.MediaType == "document" {
			return !l.Context
		}
		return mayDeliver(l) && parties(l)
	}
	// After a sent file or image, the same person's next few lines go too
	// (up to afterLines, within afterWindow): they say what it is ("بس
	// قعدت اخلص عقدك"). A screenshot alone rarely names the task.
	const afterLines, afterWindow = 5, 15 * 60
	var picked []Line
	var lastSend Line
	left := 0
	for _, l := range lines {
		after := false
		if left > 0 && l.SenderJID == lastSend.SenderJID && l.TS-lastSend.TS <= afterWindow {
			after = true
			left--
		}
		if sends(l) {
			lastSend, left = l, afterLines
		}
		if (l.ReplyTo != "" && taskMsg[l.ReplyTo]) || taskMsg[l.MessageID] ||
			mayReportDone(l) || sends(l) || after {
			picked = append(picked, l)
		}
	}
	chunks := Split(picked, chatJID, DefaultChunkOptions(d.Loc))
	res.Chunks = len(chunks)
	if maxChunks > 0 && len(chunks) > maxChunks {
		chunks = rankChunks(chunks)
	}
	closed := map[int64]bool{}
	maybe := map[int64]bool{} // one "Maybe done" per task in a recheck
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
			if dismissedProof(d.Store, chunk, c, still, chatJID) {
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
			if closed[c.TaskID] || !afterStart(chunk, c, starts) {
				continue
			}
			switch judgeCompletion(chunk, c, still) {
			case verdictNo:
				continue
			case verdictMaybe:
				// The task stays open: a later chunk may still close it.
				c = pointAtFile(chunk, c, still)
				if maybe[c.TaskID] || d.Store.WasSuggested(c.TaskID, chatJID, trimHash(c.EvidenceID)) {
					continue
				}
				maybe[c.TaskID] = true
				res.MaybeDone = append(res.MaybeDone, c)
				if !d.DryRun {
					suggestMaybeDone(d.Store, c, chatJID)
				}
				continue
			}
			if dismissedProof(d.Store, chunk, c, still, chatJID) {
				continue
			}
			closed[c.TaskID] = true
			res.Completions = append(res.Completions, c)
			if !d.DryRun {
				completeTask(d.Store, c, chatJID)
			}
		}
	}
	// A task a later chunk closed is not "maybe" any more.
	kept := res.MaybeDone[:0]
	for _, c := range res.MaybeDone {
		if !closed[c.TaskID] {
			kept = append(kept, c)
		}
	}
	res.MaybeDone = kept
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

// mayDeliver says a line sends something: a document, an image, or a link.
// Sending the file a task is about, or a screenshot of the finished work,
// is often the only sign the work is done; nobody writes "تم". An image
// line carries its description ("[image] Screenshot of a contract ..."),
// so the model can read it. The model decides if it is the task's work.
func mayDeliver(l Line) bool {
	if l.Context {
		return false
	}
	if isSentMedia(l) {
		return true
	}
	t := strings.ToLower(l.Text)
	return strings.Contains(t, "http://") || strings.Contains(t, "https://")
}

// hasDelivery says a chunk holds a sent file or image, or the line just
// after one from the same person: something that could finish a task with
// no done word.
func hasDelivery(c Chunk) bool {
	return hasDeliveryFrom(c, nil)
}

// hasDeliveryFrom is hasDelivery, but with open tasks given an image counts
// only when one of a task's people sent it AND it comes with words: a
// caption, or a line of 3+ words from the same person within 15 minutes
// after it ("بس قعدت اخلص عقدك"). Images are common (photos, stickers,
// "تمام" after one), and each one would cost a model call. The image
// description alone does not count: every image has one.
func hasDeliveryFrom(c Chunk, open []OpenTask) bool {
	party := func(l Line) bool {
		for _, t := range open {
			if isParty(t, l) {
				return true
			}
		}
		return false
	}
	for i, l := range c.Lines {
		if l.Context {
			continue
		}
		if l.MediaType == "document" || (open == nil && isSentMedia(l)) {
			return true
		}
		if i > 0 && c.Lines[i-1].SenderJID == l.SenderJID && (c.Lines[i-1].MediaType == "document" ||
			(open == nil && isSentMedia(c.Lines[i-1]))) {
			return true
		}
		if open == nil || l.MediaType != "image" || !party(l) {
			continue
		}
		if wordCount(imageCaption(l.Text)) >= 3 {
			return true
		}
		for _, x := range c.Lines[i+1:] {
			if x.TS-l.TS > 15*60 {
				break
			}
			if !x.Context && x.SenderJID == l.SenderJID && x.MediaType == "" && wordCount(x.Text) >= 3 {
				return true
			}
		}
	}
	return false
}

// imageCaption is an image line's own words: without the "[image:path]"
// marker and the "[image] description" the describer added.
func imageCaption(text string) string {
	var keep []string
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "[image] ") {
			continue
		}
		if strings.HasPrefix(ln, "[image:") {
			if j := strings.Index(ln, "]"); j >= 0 {
				ln = ln[j+1:]
			}
		}
		keep = append(keep, ln)
	}
	return strings.Join(keep, " ")
}

func wordCount(s string) int {
	return len(strings.FieldsFunc(s, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r))
	}))
}

// rankChunks puts first the chunks most likely to close a task, when the
// cost cap cannot ask about all of them: a sent file or image, then a done
// word, then the rest (replies and the tasks' own messages). Inside each
// group the order stays by time.
func rankChunks(chunks []Chunk) []Chunk {
	score := func(c Chunk) int {
		if hasDelivery(c) {
			return 2
		}
		for _, l := range c.Lines {
			if !l.Context && mayReportDone(l) {
				return 1
			}
		}
		return 0
	}
	out := make([]Chunk, 0, len(chunks))
	for s := 2; s >= 0; s-- {
		for _, c := range chunks {
			if score(c) == s {
				out = append(out, c)
			}
		}
	}
	return out
}
