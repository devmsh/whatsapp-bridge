package extract

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"whatsapp-bridge-v2/internal/circlecls"
	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/llmlog"
)

// The run: select, read, chunk, ask, check, write.
//
// The order matters in one particular way. The watermark moves only after a
// chunk has been written successfully, so a run that dies half way costs
// nothing but the work it already did — the next run picks up exactly where
// this one stopped, and re-running is always safe.

type Deps struct {
	Store     *db.Store
	Extractor Extractor
	Loc       *time.Location
	// DryRun reads and asks, but writes nothing. The evaluation command uses it
	// to measure a model without filling the task list with its mistakes.
	DryRun bool
	// Circles picks a circle for a new task when the sure rules say nothing
	// (see internal/circlecls). nil: such a task stays unclassified.
	Circles circlecls.Classifier
}

type RunSpec struct {
	ChatJID string
	// Since and Until bound the window. Since 0 means "use the stored
	// watermark", which is the normal case.
	Since, Until int64
	RunID        string
}

type Result struct {
	Chunks  int
	Skipped int
	// Proposed, Verified and Rejected count THEMES: proposed by the model,
	// kept, and dropped. Rejections counts the reasons, per item.
	Proposed    int
	Verified    int
	Rejected    int
	Completions int
	// MaybeDone counts claimed completions the model was not sure of
	// (confidence 0.5 to 0.8): the task got a "Maybe done" mark, not closed.
	MaybeDone int
	// NewThemes and Attached split Verified: a theme that became a new task,
	// and one whose items were added to an open task.
	NewThemes int
	Attached  int
	// Tasks are the new tasks written, so a caller can report them without a
	// second query. Empty on a dry run.
	Tasks []db.Task
	// Rejections says why things were dropped, keyed by reason.
	Rejections map[RejectReason]int
	// Outcomes is every proposal and what became of it. A dry run writes
	// nothing, so this is the only way to see what a model actually answered —
	// which is what the evaluation command scores.
	Outcomes []Outcome
	// ChunkMS is how long each extract call took, for the median latency.
	ChunkMS []int64
	// FailedChunks counts model calls that errored. A run that swallows these
	// looks exactly like a model that found nothing, which is how a wrong
	// model name once scored "0 precision" instead of "not installed".
	FailedChunks int
	// LastError is the most recent chunk failure, so a caller can say why.
	LastError string
}

// Outcome is one proposed ITEM and the decision made about it. Title is the
// theme's title; ItemText is the item itself.
type Outcome struct {
	ChunkIndex int
	Title      string
	ItemText   string
	// ThemeID says which theme a kept item ended in: a task id, or on a dry
	// run a negative number that stands for a theme made in this run.
	ThemeID int64
	// Direction is the one code confirmed: on_me, asked_by_me or team_client.
	Direction  string
	EvidenceID string
	// Evidence is the quote the model gave. Kept so the evaluation command can
	// re-check it against the raw message, by a path that does not run Verify.
	Evidence   string
	Confidence float64
	Kept       bool
	// Reason is empty when Kept. OwnerJID and DueAt are filled only when kept,
	// because they are resolved after the checks pass.
	Reason   RejectReason
	OwnerJID string
	DueAt    int64
	// Resolvable says the evidence message carried a mention or was a reply —
	// something an owner could be read from. Without it, "unknown" is the
	// correct answer, and scoring the owner would be scoring a guess.
	Resolvable bool
}

// forwardWindow is how far to look for the original of a forwarded message.
// A week is generous; the same instruction pushed into another group usually
// arrives within minutes.
const forwardWindow = 7 * 24 * 3600

// dedupeWindow is how far back an open task counts as "the same work said
// again" rather than a fresh ask.
const dedupeWindow = 14 * 24 * 3600

// Run extracts themes from one chat: a few bigger pieces of work, each with
// its grouped items, and only work on me or asked by me — or, in a client
// chat, a client's request to my team.
func Run(ctx context.Context, d Deps, spec RunSpec, progress func(string)) (Result, error) {
	res := Result{Rejections: map[RejectReason]int{}}
	say := func(format string, args ...any) {
		if progress != nil {
			progress(fmt.Sprintf(format, args...))
		}
	}
	if d.Loc == nil {
		d.Loc = time.UTC
	}

	// Nothing hidden, archived or deleted is ever read. This is the same gate
	// every other AI feature uses, checked here rather than trusted upstream.
	if d.Store.IsChatExcludedFromAI(spec.ChatJID) {
		return res, fmt.Errorf("chat is hidden, archived or deleted")
	}

	since := spec.Since
	if since == 0 {
		since = watermark(d.Store, spec.ChatJID)
	}
	until := spec.Until
	if until == 0 {
		until = time.Now().Unix()
	}

	lines, err := FetchLines(d.Store, spec.ChatJID, since, until)
	if err != nil {
		return res, fmt.Errorf("read chat: %w", err)
	}
	if len(lines) == 0 {
		say("nothing new since the last run")
		return res, nil
	}

	people, ownName, isGroup, err := Roster(d.Store, spec.ChatJID)
	if err != nil {
		return res, fmt.Errorf("roster: %w", err)
	}
	chatName := chatDisplayName(d.Store, spec.ChatJID)
	isClient := d.Store.IsClientChat(spec.ChatJID)

	open := openTasks(d.Store, spec.ChatJID)
	origins := map[string]bool{}
	for _, t := range open {
		if t.OriginMessageID != "" {
			origins[t.OriginMessageID] = true
		}
	}

	chunks := Split(lines, spec.ChatJID, DefaultChunkOptions(d.Loc))
	res.Chunks = len(chunks)
	say("%d new messages in %d chunk(s)", len(lines), len(chunks))

	meta := RunMeta{RunID: spec.RunID, Engine: d.Extractor.Name(), ChatJID: spec.ChatJID}

	// Every model call below is tagged with the run and the chat, so the debug
	// screen can group a run's calls together and show what was actually sent.
	ctx = llmlog.With(ctx, llmlog.Tag{
		RunID: spec.RunID, Service: "tasks", ChatJID: spec.ChatJID,
	})

	// A message carried into the next chunk as context can now produce an
	// item, so the same message can be reported twice in one run. The
	// database catches that between runs; within a run nothing is written on
	// a dry run, so the guard has to live here too.
	seen := map[string]bool{}

	// The themes the model may add to: the chat's open ones, and every theme
	// this run makes, so the next chunk can grow it instead of starting a
	// second one.
	me := LoadSelf(d.Store)
	known := openThemes(d.Store, spec.ChatJID, me, isClient)
	// closeTheme forgets a theme that was finished during this run, so no
	// later chunk adds items to it, and no completion is asked about it again.
	closeTheme := func(id int64) {
		k := known[:0]
		for _, t := range known {
			if t.ID != id {
				k = append(k, t)
			}
		}
		known = k
		o := open[:0]
		for _, t := range open {
			if t.ID != id {
				o = append(o, t)
			}
		}
		open = o
	}
	replyFromMe := func(msgID string) bool {
		var v int
		d.Store.DB.QueryRow(`SELECT COALESCE(is_from_me,0) FROM messages
			WHERE id = ? AND chat_jid = ?`, msgID, spec.ChatJID).Scan(&v)
		return v == 1
	}
	dryID := int64(0)

	// checkDone asks the model which open tasks the chunk finishes. It runs
	// only when there is something open, after the cheap rule had its turn.
	checkDone := func(chunk Chunk) {
		if len(open) == 0 {
			return
		}
		started := time.Now()
		cOut, err := d.Extractor.CheckCompletion(ctx, CompletionInput{Chunk: chunk, Open: open})
		if err != nil {
			return
		}
		kept := 0
		for _, c := range cOut.Completions {
			switch judgeCompletion(chunk, c, open) {
			case verdictNo:
				continue
			case verdictMaybe:
				// Not sure: the task stays open (and watched) with a
				// "Maybe done" mark for the user.
				c = pointAtFile(chunk, c, open)
				if d.Store.WasSuggested(c.TaskID, spec.ChatJID, trimHash(c.EvidenceID)) {
					continue
				}
				if !d.DryRun {
					suggestMaybeDone(d.Store, c, spec.ChatJID)
				}
				res.MaybeDone++
				continue
			}
			if dismissedProof(d.Store, chunk, c, open, spec.ChatJID) {
				continue
			}
			kept++
			res.Completions++
			if !d.DryRun {
				completeTask(d.Store, c, spec.ChatJID)
			}
			closeTheme(c.TaskID)
		}
		if !d.DryRun {
			RecordCall(d.Store, meta, "completion", chunk, time.Since(started),
				len(cOut.Completions), kept, len(cOut.Completions)-kept)
		}
	}

	for _, chunk := range chunks {
		if err := ctx.Err(); err != nil {
			return res, err
		}

		// Completions code can settle on its own: a reply to a task's origin
		// saying "تم" needs no model and admits no doubt.
		for _, c := range DoneReplies(chunk.Lines, open) {
			if dismissedProof(d.Store, chunk, c, open, spec.ChatJID) {
				continue
			}
			if !d.DryRun {
				completeTask(d.Store, c, spec.ChatJID)
			}
			res.Completions++
			closeTheme(c.TaskID)
		}

		if Skippable(chunk, origins) {
			// Nothing here is new work. But a sent file, or an image from a
			// task's people, can still finish an open task, so the
			// completion check runs. Done words stay with
			// DoneReplies, as before.
			if hasDeliveryFrom(chunk, open) {
				checkDone(chunk)
			}
			res.Skipped++
			say("chunk %d skipped — nothing in it could be work", chunk.Index)
			continue
		}

		given := map[int64]bool{}
		for _, t := range known {
			given[t.ID] = true
		}

		started := time.Now()
		out, err := d.Extractor.Extract(ctx, ExtractInput{
			Chunk: chunk, Roster: people, OwnName: ownName,
			ChatName: chatName, IsGroup: isGroup, IsClientChat: isClient,
			OpenThemes: append([]OpenTheme{}, known...),
		})
		if err != nil {
			// One bad chunk must not cost the whole run, and the watermark has
			// not moved, so the next run will see these messages again.
			// The run stops here. Going on would let a later chunk move the
			// watermark past these unread messages; the next run starts again
			// from this chunk.
			say("chunk %d failed, stopping here: %v", chunk.Index, err)
			res.FailedChunks++
			res.LastError = err.Error()
			return res, nil
		}
		res.ChunkMS = append(res.ChunkMS, time.Since(started).Milliseconds())

		verified, rejected := 0, 0
		// Survivors of every code check, held back for the second opinion.
		type survivor struct {
			th       KeptTheme
			pending  []Outcome
			proposal ProposedTask
		}
		var survivors []survivor

		for _, p := range out.Themes {
			res.Proposed++
			title := strings.TrimSpace(p.Title)

			drop := func(base Outcome, q ProposedTask, reason RejectReason) {
				res.Rejections[reason]++
				base.Reason = reason
				res.Outcomes = append(res.Outcomes, base)
				if !d.DryRun {
					RecordRejection(d.Store, meta, q, reason)
				}
			}

			// Which theme the items go to. Only an id we gave counts; any
			// other id is treated as a new theme, never as a random task.
			attach := int64(0)
			if p.ThemeID != 0 {
				if given[p.ThemeID] {
					attach = p.ThemeID
				} else {
					res.Rejections[RejectUnknownTheme]++
				}
			}

			var items []Verified
			var dirs []string
			var pending []Outcome
			for _, it := range p.Items {
				text := strings.TrimSpace(it.Text)
				if text == "" {
					text = title
				}
				q := ProposedTask{
					Title: text, OwnerText: p.OwnerText, EvidenceID: it.EvidenceID,
					Evidence: it.Evidence, DueText: p.DueText,
					PriorityHint: p.PriorityHint, Confidence: p.Confidence,
				}
				base := Outcome{
					ChunkIndex: chunk.Index, Title: title, ItemText: text,
					EvidenceID: trimHash(it.EvidenceID), Evidence: it.Evidence,
					Confidence: p.Confidence,
				}
				if title == "" || len([]rune(title)) > 140 {
					drop(base, q, RejectEmptyTitle)
					continue
				}
				v, reason, ok := Verify(chunk, q)
				if !ok {
					drop(base, q, reason)
					continue
				}
				base.EvidenceID = v.Line.MessageID
				if seen[v.Line.MessageID] || itemTaken(d.Store, spec.ChatJID, v.Line.MessageID) {
					// This very message is already an item somewhere — in
					// this run, in an open theme, or in one the user rejected.
					res.Rejections["duplicate"]++
					base.Reason = "duplicate"
					res.Outcomes = append(res.Outcomes, base)
					continue
				}
				dir := DirectionIn(v.Line, chunk.Lines, me, isGroup, isClient, p.Direction, replyFromMe)
				if dir == "" {
					drop(base, q, RejectNotMine)
					continue
				}
				if dir == DirAskedByMe && HandedOff(v.Line, me, people) {
					// "خلصيها بالتنسيق مع @X": X follows up, not me. Not a
					// reminder for me.
					drop(base, q, RejectHandedOff)
					continue
				}
				seen[v.Line.MessageID] = true
				base.Direction = dir
				items = append(items, v)
				dirs = append(dirs, dir)
				pending = append(pending, base)
			}
			if len(items) == 0 {
				// No item code could confirm. The whole theme goes.
				rejected++
				res.Rejected++
				continue
			}

			// One theme, one direction: the assignee must be right. A NEW
			// theme that mixes directions is split, the model's direction
			// first. Items for an open theme all go to that theme. In a
			// one-to-one chat the parts join again when they are written
			// (sameTitleTheme): the first kind wins.
			order := []string{}
			if p.Direction == DirOnMe || p.Direction == DirAskedByMe || p.Direction == DirTeamClient {
				order = append(order, p.Direction)
			}
			for _, x := range []string{DirOnMe, DirAskedByMe, DirTeamClient} {
				if x != p.Direction {
					order = append(order, x)
				}
			}
			for _, dir := range order {
				var gItems []Verified
				var gPending []Outcome
				for i := range items {
					if dirs[i] == dir {
						gItems = append(gItems, items[i])
						gPending = append(gPending, pending[i])
					}
				}
				if len(gItems) == 0 {
					continue
				}
				first := gItems[0]

				owner, creator := "", ""
				if dir == DirAskedByMe {
					owner, _ = ResolveOwner(first, people)
					if me.Is(owner) {
						// "I'll do it" written by me: the work is mine after all.
						dir = DirOnMe
					} else if owner == "" && !isGroup {
						// In a one-to-one chat there is only one other person.
						for _, pp := range people {
							if !me.Is(pp.JID) {
								owner = pp.JID
								break
							}
						}
					}
					creator = me.JID
				}
				if dir == DirTeamClient {
					// The owner is the team member the client named or
					// answered, or nobody when the chat does not say. Never
					// the client who asked.
					owner, _ = ResolveOwner(first, people)
					if sameParty(owner, first.Line.SenderJID) {
						owner = ""
					}
					if me.Is(owner) {
						dir = DirOnMe
					} else {
						creator = first.Line.SenderJID
					}
				}
				if dir == DirOnMe {
					owner = me.JID
					creator = first.Line.SenderJID
					if first.Line.FromMe || creator == "" {
						creator = me.JID
					}
				}

				// The same work stays one theme. When the model names an open
				// theme, every item goes there, whatever its direction: the
				// theme keeps the kind and assignee it was made with (the
				// first kind wins). Live case: Alaa asked me for a scope of
				// work (on me), a month later I asked him for two contracts
				// for it (asked by me); the old direction rule made a second
				// theme with the same title.
				//
				// In a group that is not enough: my request to Ali must not
				// land in my own theme or in Bob's. There the owner must be
				// the theme's assignee, or else the old rule holds (the same
				// direction).
				target := int64(0)
				if attach != 0 {
					if t, ok := findTheme(known, attach); ok {
						if !isGroup || sameParty(owner, t.AssigneeJID) || t.Direction == dir {
							target = attach
						}
					}
				}
				// Otherwise code may attach by title, but only inside this
				// chat: a near-same title with the same direction and owner,
				// or the same title (see sameTitleTheme for the group rule).
				if target == 0 && title != "" {
					target = similarTheme(known, title, spec.ChatJID, dir, owner)
				}
				if target == 0 && title != "" {
					target = sameTitleTheme(known, title, spec.ChatJID, owner, isGroup, firstItemTS(gItems))
				}

				fwd := map[string][2]string{}
				for _, v := range gItems {
					if c, m := ForwardedOrigin(d.Store, v.Line, spec.ChatJID, forwardWindow); c != "" {
						fwd[v.Line.MessageID] = [2]string{c, m}
					}
				}
				dueAt := ResolveDue(p.DueText, first.Line.TS, d.Loc)
				for i := range gPending {
					gPending[i].Direction = dir
					gPending[i].OwnerJID = owner
					gPending[i].DueAt = dueAt
					gPending[i].Resolvable = len(gItems[i].Line.Mentions) > 0 || gItems[i].Line.ReplyTo != ""
				}

				survivors = append(survivors, survivor{
					th: KeptTheme{
						AttachTo: target, Title: title, Direction: dir,
						Priority: p.PriorityHint, Confidence: p.Confidence,
						Items: gItems, OwnerJID: owner, CreatorJID: creator,
						DueAt: dueAt, DueText: p.DueText, Forwards: fwd,
					},
					pending: gPending,
					proposal: ProposedTask{
						Title: title, OwnerText: p.OwnerText,
						EvidenceID: first.Line.MessageID, Evidence: first.Task.Evidence,
					},
				})
			}
		}

		// The second opinion. Code has checked everything code can check; what
		// is left is the judgement call: is this worth a reminder in a week?
		jitems := make([]JudgeItem, 0, len(survivors))
		for _, sv := range survivors {
			texts := make([]string, 0, len(sv.th.Items))
			for _, v := range sv.th.Items {
				texts = append(texts, v.Task.Title)
			}
			jitems = append(jitems, JudgeItem{
				Title: sv.th.Title, Evidence: sv.th.Items[0].Task.Evidence,
				EvidenceID: sv.th.Items[0].Line.MessageID,
				Items:      texts, Direction: sv.th.Direction,
			})
		}
		keep := judgeItems(ctx, d, chunk, jitems, say)
		// A failed write stops the run before the watermark moves, so the
		// next run reads this chunk again.
		writeFailed := false

		for i, sv := range survivors {
			if !keep[i] {
				rejected++
				res.Rejected++
				res.Rejections[RejectNotWork]++
				for _, o := range sv.pending {
					o.Reason = RejectNotWork
					res.Outcomes = append(res.Outcomes, o)
				}
				if !d.DryRun {
					RecordRejection(d.Store, meta, sv.proposal, RejectNotWork)
				}
				// Free the messages again: a later chunk may still use them.
				for _, v := range sv.th.Items {
					delete(seen, v.Line.MessageID)
				}
				continue
			}

			texts := make([]string, 0, len(sv.th.Items))
			for _, v := range sv.th.Items {
				texts = append(texts, v.Task.Title)
			}
			themeID := sv.th.AttachTo
			if themeID == 0 {
				// Checked again here, because known now holds the themes
				// this chunk already wrote. In a one-to-one chat a theme the
				// model gave in two directions stays one theme: the first
				// part makes it, the next parts join it.
				themeID = sameTitleTheme(known, sv.th.Title, spec.ChatJID, sv.th.OwnerJID, isGroup,
					firstItemTS(sv.th.Items))
				sv.th.AttachTo = themeID
			}
			if themeID != 0 && !d.DryRun {
				if _, err := AppendToTheme(d.Store, meta, sv.th); err != nil {
					if errors.Is(err, ErrThemeClosed) {
						// Closed since we read it: the items start a new theme.
						closeTheme(themeID)
						themeID = 0
						sv.th.AttachTo = 0
					} else {
						say("could not add to theme %d, stopping here: %v", themeID, err)
						writeFailed = true
						break
					}
				}
			}
			if themeID != 0 {
				for k := range known {
					if known[k].ID == themeID {
						known[k].Items = append(known[k].Items, texts...)
						if ts := lastItemTS(sv.th.Items); ts > known[k].LastTS {
							known[k].LastTS = ts
						}
					}
				}
				res.Attached++
			} else {
				if d.DryRun {
					dryID--
					themeID = dryID
				} else {
					task, err := PersistTheme(ctx, d.Store, d.Circles, meta, sv.th)
					if err != nil {
						say("could not save %q, stopping here: %v", sv.th.Title, err)
						writeFailed = true
						break
					}
					themeID = task.ID
					res.Tasks = append(res.Tasks, *task)
				}
				known = append(known, OpenTheme{
					ID: themeID, Title: sv.th.Title, Items: texts,
					ChatJID: spec.ChatJID, Direction: sv.th.Direction, AssigneeJID: sv.th.OwnerJID,
					LastTS: lastItemTS(sv.th.Items),
				})
				// Watch the new task for completions in the rest of this run.
				// A first run or a backfill reads weeks of messages at once:
				// without this, the "done" message comes in a later chunk,
				// nobody asks about it, and the watermark moves past it for
				// good.
				originID := sv.th.Items[0].Line.MessageID
				open = append(open, OpenTask{
					ID: themeID, Title: sv.th.Title,
					OwnerName:     contactName(d.Store, sv.th.OwnerJID),
					OriginChatJID: spec.ChatJID, OriginMessageID: originID,
					MessageIDs:  itemMessageIDs(sv.th),
					AssigneeJID: sv.th.OwnerJID, OwnerIsMe: me.Is(sv.th.OwnerJID),
					AskedAt:      sv.th.Items[0].Line.TS,
					CreatorJID:   sv.th.CreatorJID,
					CreatorName:  contactName(d.Store, sv.th.CreatorJID),
					CreatorIsMe:  sv.th.CreatorJID != "" && me.Is(sv.th.CreatorJID),
					OwnerForms:   idForms(d.Store, sv.th.OwnerJID),
					CreatorForms: idForms(d.Store, sv.th.CreatorJID),
				})
				if originID != "" {
					origins[originID] = true
				}
				res.NewThemes++
			}
			verified++
			res.Verified++
			for _, o := range sv.pending {
				o.Kept = true
				o.ThemeID = themeID
				res.Outcomes = append(res.Outcomes, o)
			}
		}
		if !d.DryRun {
			RecordCall(d.Store, meta, "extract", chunk, time.Since(started),
				len(out.Themes), verified, rejected)
		}
		if writeFailed {
			res.FailedChunks++
			res.LastError = "could not write a theme"
			return res, nil
		}
		say("chunk %d: %d theme(s) proposed, %d kept", chunk.Index, len(out.Themes), verified)

		checkDone(chunk)

		// The watermark moves per chunk, not per run. A failure later costs
		// only the chunks after this one.
		if !d.DryRun && len(chunk.Lines) > 0 {
			last := chunk.Lines[len(chunk.Lines)-1]
			setWatermark(d.Store, spec.ChatJID, last.TS)
		}
	}

	return res, nil
}

// The confidence bars of a claimed completion. At closeBar or more the code
// closes the task. From maybeBar up to closeBar the task stays open and gets
// a "Maybe done" mark with the proof, for the user to settle with one click.
const (
	closeBar = 0.8
	maybeBar = 0.5
)

// completionVerdict is what the code does with a claimed completion.
type completionVerdict int

const (
	verdictNo    completionVerdict = iota // drop it
	verdictMaybe                          // mark the task "Maybe done"
	verdictClose                          // close the task
)

// verifyCompletion says a claimed completion may close the task.
func verifyCompletion(c Chunk, p ProposedCompletion, open []OpenTask) bool {
	return judgeCompletion(c, p, open) == verdictClose
}

// judgeCompletion holds a claimed completion to the same standard as a task:
// the words must be in the message named, and the task must be one we asked
// about. The code checks are the same for both bars; only the confidence
// decides between close and maybe.
func judgeCompletion(c Chunk, p ProposedCompletion, open []OpenTask) completionVerdict {
	if p.Confidence < maybeBar {
		return verdictNo
	}
	if !checkCompletion(c, p, open) {
		return verdictNo
	}
	if p.Confidence >= closeBar {
		return verdictClose
	}
	return verdictMaybe
}

// checkCompletion is the code checks of a claimed completion, without the
// confidence.
func checkCompletion(c Chunk, p ProposedCompletion, open []OpenTask) bool {
	id := trimHash(p.EvidenceID)
	known := false
	var task OpenTask
	for _, t := range open {
		if t.ID == p.TaskID {
			task = t
			// The message that asked for the work cannot also be the news
			// that it is done. This matters now that a task made earlier in
			// the same chunk is on the open list.
			if t.OriginMessageID != "" && t.OriginMessageID == id {
				return false
			}
			known = true
			break
		}
	}
	if !known {
		return false
	}
	for _, l := range c.Lines {
		if l.MessageID == id && !l.Context {
			return afterAsk(c, task, l) && fileFromParty(c, task, l) && quoteMatches(l, p.Evidence) &&
				!LooksUnfinished(l.Text)
		}
	}
	return false
}

// unfinishedWords say part of the work is still open or comes later. The
// model may quote the one happy clause of a mixed message ("جهزتله كل
// المطلوب وارسلته") and miss the rest ("ما عرفنا نجيب البرنت ... بتابع معاه
// من الأحد"). The quote is checked against the WHOLE message, so such a
// message never closes a task. Whole words only, on normalised text.
var unfinishedWords = []string{
	"لسا", "لسه", "لسى", "لسة", "لساتني", "بعدين", "بكرة", "بكرا", "بكره",
	"بتابع", "هتابع", "حتابع", "باقي", "ناقص", "ناقصة",
	// Not "later" or "pending": a finished report often says "to remove it
	// later, ..." (tasks 342 and 526). "tomorrow" stays, like "بكرة".
	"tomorrow",
}

// unfinishedPhrases are the same, as words in a row.
var unfinishedPhrases = []string{
	"ما عرفنا", "ما قدرنا", "ما قدرت", "ما زبط", "ما وصل", "مش جاهز", "مو جاهز", "مش خالص",
	"ما خلص", "ما خلصت", "لم ينته", "لم يكتمل", "من الأحد", "من الاحد",
	"not yet", "not done", "not finished", "still working", "still need", "will send", "will finish",
	"first draft", "in progress",
}

// negationWords, just before an unfinished word, turn it around.
var negationWords = map[string]bool{
	"ما": true, "مش": true, "مو": true, "لا": true, "مافي": true, "no": true, "not": true, "nothing": true,
}

// conditionWords, just after "بتابع", make it a follow-up only if needed.
var conditionWords = map[string]bool{
	// Not "ان": "بتابع ان شاء الله" is a real "later".
	"لو": true, "اذا": true, "إذا": true, "if": true,
}

// LooksUnfinished says a message also says the work is not finished yet,
// failed, or will be done later.
func LooksUnfinished(raw string) bool {
	words := strings.FieldsFunc(normalise(raw), func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'')
	})
	for i, w := range words {
		x := strings.TrimPrefix(strings.TrimPrefix(w, "و"), "ف")
		for _, u := range unfinishedWords {
			if w != u && x != u {
				continue
			}
			// "ما باقي شي", "مش ناقص شي": nothing left.
			if i > 0 && negationWords[words[i-1]] {
				continue
			}
			// "وبتابع لو في تعديل": a follow-up only if needed.
			if i+1 < len(words) && conditionWords[words[i+1]] {
				continue
			}
			return true
		}
	}
	joined := " " + strings.Join(words, " ") + " "
	for _, p := range unfinishedPhrases {
		if strings.Contains(joined, " "+normalise(p)+" ") {
			return true
		}
	}
	return false
}

// afterAsk says the evidence came after the task was asked. News from
// before the ask cannot be news that the task is done. The ask time is the
// task's own, or else its origin line in this chunk.
func afterAsk(c Chunk, t OpenTask, l Line) bool {
	asked := t.AskedAt
	if asked == 0 {
		for _, x := range c.Lines {
			if x.MessageID == t.OriginMessageID {
				asked = x.TS
			}
		}
	}
	return asked == 0 || l.TS > asked
}

// fileFromParty: a sent file or image is proof only when one of the
// task's two people sent it: the owner, or the person who asked (he may do
// the work himself and send a screenshot of it). Never a third person. For
// work on me the owner is a message from me; else the assignee.
//
// The person who asked often sends material to START the work ("do it like
// this" and a screenshot), right after he asks. So his file or image counts
// only with a real gap: at least requesterGap after the ask, and not in the
// same chunk as the ask (unless a day apart). With no ask time known, no file is proof: nothing
// says it came after. The model still decides if it is the finished work.
func fileFromParty(c Chunk, t OpenTask, l Line) bool {
	if !isSentMedia(l) {
		return true
	}
	if t.AskedAt == 0 || l.TS <= t.AskedAt {
		return false
	}
	if isOwner(t, l) {
		return true
	}
	if !isRequester(t, l) {
		return false
	}
	gap := l.TS - t.AskedAt
	if gap < requesterGap {
		return false
	}
	// The same chunk as the ask is the same talk. A recheck puts the ask in
	// with lines from days later, only so the model can match them; there a
	// gap of a day is talk enough apart.
	if gap < sameTalkGap {
		for _, x := range c.Lines {
			if x.MessageID == t.OriginMessageID {
				return false
			}
		}
	}
	return true
}

// requesterGap is the least time between the ask and a file from the person
// who asked, for that file to count as the finished work. Past sameTalkGap,
// the ask may share the chunk.
const requesterGap, sameTalkGap = 3600, 86400

// isParty says the line comes from the task's owner or its requester.
func isParty(t OpenTask, l Line) bool {
	return isOwner(t, l) || isRequester(t, l)
}

// isOwner says the line comes from the person who must do the work. With
// no owner known, nobody is the owner.
func isOwner(t OpenTask, l Line) bool {
	if l.FromMe {
		return t.OwnerIsMe
	}
	return !t.OwnerIsMe && t.AssigneeJID != "" && sameForms(l.SenderJID, t.AssigneeJID, t.OwnerForms)
}

// isRequester says the line comes from the person who asked for the work.
func isRequester(t OpenTask, l Line) bool {
	if l.FromMe {
		return t.CreatorIsMe
	}
	return !t.CreatorIsMe && t.CreatorJID != "" && sameForms(l.SenderJID, t.CreatorJID, t.CreatorForms)
}

// sameForms says sender is the person jid, in any known id form.
func sameForms(sender, jid string, forms []string) bool {
	from := partyDigits(sender)
	if from == "" {
		return false
	}
	if from == partyDigits(jid) {
		return true
	}
	for _, f := range forms {
		if f != "" && f == from {
			return true
		}
	}
	return false
}

// idForms are the bare digits of every id form of a person: the JID's own
// digits, and its phone or LID twin from the contacts table.
func idForms(store *db.Store, jid string) []string {
	d := partyDigits(jid)
	if d == "" {
		return nil
	}
	seen := map[string]bool{d: true}
	out := []string{d}
	rows, err := store.DB.Query(`SELECT COALESCE(jid,''), COALESCE(phone,''), COALESCE(lid,'') FROM contacts
		WHERE jid = ?1 OR phone = ?2 OR lid = ?2 OR lid = ?2 || '@lid' OR jid = ?2 || '@lid'`, jid, d)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var a, b, c string
		if rows.Scan(&a, &b, &c) != nil {
			continue
		}
		for _, x := range []string{a, b, c} {
			if x = partyDigits(x); x != "" && !seen[x] {
				seen[x] = true
				out = append(out, x)
			}
		}
	}
	return out
}

// isSentMedia says a line is a sent document or image.
func isSentMedia(l Line) bool {
	return l.MediaType == "document" || l.MediaType == "image"
}

func trimHash(s string) string {
	if len(s) > 0 && s[0] == '#' {
		return s[1:]
	}
	return s
}

// pointAtFile picks the message a "Maybe done" mark points at. When the
// model named the words that came with a sent file or image ("بس قعدت اخلص
// عقدك" a few minutes after two screenshots), the file is the proof the user
// must look at. So the mark points at the first file or image the same
// person sent within the 15 minutes before those words (one that could
// count as proof for this task). Else it keeps the message the model named.
// Only for a mark: closing a task keeps the model's message.
func pointAtFile(c Chunk, p ProposedCompletion, open []OpenTask) ProposedCompletion {
	var task OpenTask
	for _, t := range open {
		if t.ID == p.TaskID {
			task = t
		}
	}
	id := trimHash(p.EvidenceID)
	idx := -1
	for i, l := range c.Lines {
		if l.MessageID == id && !l.Context {
			idx = i
			break
		}
	}
	if idx < 0 || isSentMedia(c.Lines[idx]) {
		return p
	}
	named := c.Lines[idx]
	file := ""
	for i := idx - 1; i >= 0; i-- {
		l := c.Lines[i]
		if named.TS-l.TS > 15*60 {
			break
		}
		if l.Context || l.SenderJID != named.SenderJID || !isSentMedia(l) {
			continue
		}
		if afterAsk(c, task, l) && fileFromParty(c, task, l) && task.OriginMessageID != l.MessageID {
			file = l.MessageID
		}
	}
	if file != "" {
		p.EvidenceID = file
	}
	return p
}

// suggestMaybeDone saves a "Maybe done" mark. A message the user already
// dismissed for this task is never saved again (the row stays). It says
// whether a new mark was saved.
func suggestMaybeDone(store *db.Store, c ProposedCompletion, chatJID string) bool {
	ok, _ := store.AddMaybeDone(c.TaskID, chatJID, trimHash(c.EvidenceID), c.Confidence, c.Evidence)
	return ok
}

// dismissedProof says the user already said "No" to this message for this
// task: the message the model named, or the file a mark would point at. Such
// a message never closes the task, at any confidence.
func dismissedProof(store *db.Store, c Chunk, p ProposedCompletion, open []OpenTask, chatJID string) bool {
	if store.WasDismissed(p.TaskID, chatJID, trimHash(p.EvidenceID)) {
		return true
	}
	f := pointAtFile(c, p, open)
	return store.WasDismissed(p.TaskID, chatJID, trimHash(f.EvidenceID))
}

func completeTask(store *db.Store, c ProposedCompletion, chatJID string) {
	// The 'completion' role is what marks the task done, including when the
	// news arrives in a different chat from the one that created it.
	if store.LinkTaskMessage(c.TaskID, chatJID, trimHash(c.EvidenceID), "completion") == nil {
		store.SupersedeMaybeDone(c.TaskID)
	}
}

func watermark(store *db.Store, chatJID string) int64 {
	var ts int64
	store.DB.QueryRow(`SELECT COALESCE(last_msg_ts, 0) FROM chat_extraction_state
		WHERE chat_jid = ?`, chatJID).Scan(&ts)
	return ts
}

func setWatermark(store *db.Store, chatJID string, ts int64) {
	now := time.Now().Unix()
	store.DB.Exec(`INSERT INTO chat_extraction_state (chat_jid, last_msg_ts, updated_at)
		VALUES (?,?,?)
		ON CONFLICT(chat_jid) DO UPDATE SET
			last_msg_ts = MAX(chat_extraction_state.last_msg_ts, excluded.last_msg_ts),
			updated_at = excluded.updated_at`, chatJID, ts, now)
}

// contactName is the stored name for a JID, or "" when there is none.
func contactName(store *db.Store, jid string) string {
	if jid == "" {
		return ""
	}
	var name string
	store.DB.QueryRow(`SELECT COALESCE(NULLIF(name,''), NULLIF(push_name,''), '')
		FROM contacts WHERE jid = ? OR lid = ? LIMIT 1`, jid, jid).Scan(&name)
	return name
}

// openTasks are the tasks a chat may report done. A task is watched in:
//   - the chat it started in;
//   - every group of a circle it is filed under;
//   - the direct chat of its owner, when that person is in the task's
//     circle: work asked for in the team group is often reported done in a
//     DM. Only the owner's own DM: a circle can hold hundreds of contacts,
//     and each of them seeing every task would be noise and cost;
//   - every chat it already has a message in (an update or a forward), so
//     work that moved to another chat can be closed there too;
//   - for a task in no circle, every group where both I and the task's
//     other person are members. The other person is the DM peer for a task
//     made in a DM, else the creator of work on me, or the assignee of work
//     I asked for. Work agreed in a DM is often delivered in a group. A task
//     in a circle already has its circle's groups; adding every shared group
//     to it too would add 2,000 task-group pairs (measured) and noise.
func openTasks(store *db.Store, chatJID string) []OpenTask {
	// My two id forms, as bare digits, the way group_participants keeps them.
	me := LoadSelf(store)
	myPhone := partyDigits(me.JID)
	myLID := myPhone
	for d := range me.digits {
		if d != myPhone && d != "" {
			myLID = d
		}
	}
	if myPhone == "" {
		myPhone, myLID = "-", "-" // no own id known: the group rule matches nothing
	}
	rows, err := store.DB.Query(`
		SELECT DISTINCT t.id, t.title, COALESCE(c.name, ''),
		       COALESCE(t.origin_chat_jid,''), COALESCE(t.origin_message_id,''),
		       COALESCE(t.assignee_jid,''), COALESCE(t.creator_jid,''), COALESCE(cr.name,''),
		       COALESCE((SELECT MIN(m.timestamp) FROM messages m
		                  WHERE m.id = t.origin_message_id AND m.chat_jid = t.origin_chat_jid), 0)
		FROM tasks t
		LEFT JOIN contacts c ON c.jid = t.assignee_jid
		LEFT JOIN contacts cr ON cr.jid = t.creator_jid
		LEFT JOIN task_circles tc ON tc.task_id = t.id
		WHERE t.status NOT IN ('done','archived') AND t.review_status != 'rejected'
		  AND (t.origin_chat_jid = ?1
		       OR tc.circle_id IN (SELECT circle_id FROM circle_members
		                            WHERE member_type = 'group' AND member_ref = ?1)
		       OR (t.assignee_jid = ?1
		           AND tc.circle_id IN (SELECT circle_id FROM circle_members
		                                 WHERE member_type = 'contact' AND member_ref = ?1))
		       OR t.id IN (SELECT task_id FROM task_messages WHERE chat_jid = ?1)
		       OR (?1 LIKE '%@g.us'
		           AND NOT EXISTS (SELECT 1 FROM task_circles WHERE task_id = t.id)
		           AND EXISTS (SELECT 1 FROM group_participants WHERE group_jid = ?1
		                        AND (phone IN (?2, ?3) OR lid IN (?2, ?3)))
		           AND EXISTS (SELECT 1 FROM group_participants gp WHERE gp.group_jid = ?1
		                        AND `+peerDigits+` NOT IN ('', ?2, ?3)
		                        AND `+peerDigits+` IN (gp.phone, gp.lid))))
		ORDER BY t.updated_at DESC
		LIMIT 60`, chatJID, myPhone, myLID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []OpenTask
	for rows.Next() {
		var t OpenTask
		if rows.Scan(&t.ID, &t.Title, &t.OwnerName, &t.OriginChatJID, &t.OriginMessageID,
			&t.AssigneeJID, &t.CreatorJID, &t.CreatorName, &t.AskedAt) == nil {
			t.OwnerIsMe = me.Is(t.AssigneeJID)
			t.CreatorIsMe = t.CreatorJID != "" && me.Is(t.CreatorJID)
			out = append(out, t)
		}
	}
	rows.Close()
	for i := range out {
		out[i].MessageIDs = taskMessageIDs(store, out[i].ID, chatJID)
		out[i].OwnerForms = idForms(store, out[i].AssigneeJID)
		out[i].CreatorForms = idForms(store, out[i].CreatorJID)
	}
	return out
}

// digitsSQL is the part of a JID before "@", in SQL.
func digitsSQL(col string) string {
	return "substr(" + col + ", 1, instr(" + col + " || '@', '@') - 1)"
}

// peerDigits is the task's other person, as bare digits (see openTasks).
// ?2 and ?3 are my phone and LID digits. A rare miss: when the task keeps
// the person in one form (say the phone) and the group row has only the
// other form (only the LID), the two do not match and the group is not
// watched. Live rows mostly carry both.
var peerDigits = `(CASE
	WHEN t.origin_chat_jid LIKE '%@s.whatsapp.net' OR t.origin_chat_jid LIKE '%@lid'
	     THEN ` + digitsSQL("t.origin_chat_jid") + `
	WHEN ` + digitsSQL("t.assignee_jid") + ` IN (?2, ?3) THEN ` + digitsSQL("t.creator_jid") + `
	WHEN ` + digitsSQL("t.creator_jid") + ` IN (?2, ?3) THEN ` + digitsSQL("t.assignee_jid") + `
	ELSE '' END)`

// taskMessageIDs are a task's linked messages in one chat.
func taskMessageIDs(store *db.Store, taskID int64, chatJID string) []string {
	rows, err := store.DB.Query(`SELECT DISTINCT message_id FROM task_messages
		WHERE task_id = ? AND chat_jid = ? AND message_id != ''`, taskID, chatJID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// itemMessageIDs are the messages a new theme was built from.
func itemMessageIDs(th KeptTheme) []string {
	ids := make([]string, 0, len(th.Items))
	for _, v := range th.Items {
		ids = append(ids, v.Line.MessageID)
	}
	return ids
}

func chatDisplayName(store *db.Store, chatJID string) string {
	var name string
	store.DB.QueryRow(`
		SELECT COALESCE(NULLIF(g.name,''), NULLIF(ct.name,''), NULLIF(ct.push_name,''), '')
		FROM chats ch
		LEFT JOIN groups g ON g.jid = ch.jid
		LEFT JOIN contacts ct ON (ct.jid = ch.jid OR ct.lid = ch.jid)
		WHERE ch.jid = ?`, chatJID).Scan(&name)
	return name
}

// sameWorkTitle is how close two titles must be to be the same piece of work.
// The same number the evaluation command uses to match a proposal to a label.
const sameWorkTitle = 0.6

// similarTheme finds an open theme with nearly the same title, so a model
// that forgot the theme_id still grows the theme instead of making a second
// one. Only a theme of the SAME chat, the same direction and the same owner
// counts: a title alone must never move my request to Ali onto Sara's theme.
// 0 when there is none.
func similarTheme(known []OpenTheme, title, chatJID, dir, owner string) int64 {
	best, bestScore := int64(0), 0.0
	for _, t := range known {
		if t.ChatJID != chatJID || t.Direction != dir {
			continue
		}
		if !(t.AssigneeJID == "" && owner == "") && !sameParty(t.AssigneeJID, owner) {
			continue
		}
		if s := TitleSimilarity(t.Title, title); s >= sameWorkTitle && s > bestScore {
			best, bestScore = t.ID, s
		}
	}
	return best
}

// sameTitleTheme finds an open theme of this chat with the same title, once
// case, spaces, marks, punctuation, "ال" and Arabic letter forms are set
// aside. The direction does not count: one piece of work can be on me and
// asked by me at different times.
//
// In a one-to-one chat there are only two people, so the same title is the
// same work. Accepted risk: a short general title ("الفاتورة", "العقد") can
// join two different pieces of work with the same person. We take that over
// a second theme for the same work; review can still split it by hand. In a group the owner must match too: my own "عقد الصيانة" and my
// request to Ali with the same title are two pieces of work.
//
// Time counts too: the new item (ts, its message time) must be within
// TitleWindow of the theme's newest item. The model gives the same title to
// different work weeks apart. Live case with Alaa: "سكوب أوف ورك الاستشارات
// لعقد Balance" on 29 Sep (my scope of work, done 5 Oct) and again on
// 25 Oct (a scope reference for Selim): two pieces of work. A zero time on
// either side is not known, so it does not block.
// 0 when there is none.
func sameTitleTheme(known []OpenTheme, title, chatJID, owner string, isGroup bool, ts int64) int64 {
	key := TitleKey(title)
	if key == "" {
		return 0
	}
	for _, t := range known {
		if t.ChatJID != chatJID || TitleKey(t.Title) != key {
			continue
		}
		if !WithinTitleWindow(ts, t.LastTS) {
			continue
		}
		if isGroup && !(t.AssigneeJID == "" && owner == "") && !sameParty(t.AssigneeJID, owner) {
			continue
		}
		return t.ID
	}
	return 0
}

// TitleWindow is how close in time two items must be for the same title
// to make them one theme.
const TitleWindow = 14 * 24 * 60 * 60

// WithinTitleWindow says two message times (unix seconds) are within
// TitleWindow. A zero time is not known and counts as within.
func WithinTitleWindow(a, b int64) bool {
	if a == 0 || b == 0 {
		return true
	}
	d := a - b
	if d < 0 {
		d = -d
	}
	return d <= TitleWindow
}

// firstItemTS and lastItemTS are the oldest and newest message time of
// the items (0 when none has a time).
func firstItemTS(items []Verified) int64 {
	var ts int64
	for _, v := range items {
		if v.Line.TS > 0 && (ts == 0 || v.Line.TS < ts) {
			ts = v.Line.TS
		}
	}
	return ts
}

func lastItemTS(items []Verified) int64 {
	var ts int64
	for _, v := range items {
		if v.Line.TS > ts {
			ts = v.Line.TS
		}
	}
	return ts
}

// TitleKey is a title reduced to what makes two titles the same: lower case,
// no marks or tatweel, one space, no punctuation, no leading "ال", and one
// form for the Arabic letters people write in more than one way.
func TitleKey(s string) string {
	s = normalise(s)
	s = strings.NewReplacer(
		"\u0623", "\u0627", "\u0625", "\u0627", "\u0622", "\u0627", "\u0671", "\u0627", // أ إ آ ٱ → ا
		"\u0629", "\u0647", // ة → ه
		"\u0649", "\u064a", // ى → ي
		"\u0624", "\u0648", // ؤ → و
		"\u0626", "\u064a", // ئ → ي
	).Replace(s)
	words := strings.Fields(s)
	out := make([]string, 0, len(words))
	for _, w := range words {
		w = strings.Trim(w, ".,!?:;-_/\u060c\u061f\u061b\u2026()[]{}\"'«»")
		w = strings.TrimPrefix(w, "\u0627\u0644")
		if w != "" {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

func findTheme(known []OpenTheme, id int64) (OpenTheme, bool) {
	for _, t := range known {
		if t.ID == id {
			return t, true
		}
	}
	return OpenTheme{}, false
}

// openThemes lists the open themes the model may add to: this chat's, and
// those of the circles this chat is in. Rejected ones are left out — the
// user said no to them. A theme's direction is read from its people: on me
// when I must do it; in a client chat, team_client when somebody else asked;
// else asked by me, as before.
func openThemes(store *db.Store, chatJID string, me Self, isClient bool) []OpenTheme {
	rows, err := store.DB.Query(`
		SELECT DISTINCT t.id, t.title, COALESCE(t.description,''),
		       COALESCE(t.origin_chat_jid,''), COALESCE(t.assignee_jid,''),
		       COALESCE(t.creator_jid,''),
		       COALESCE((SELECT MAX(m.timestamp) FROM task_messages tm
		                 JOIN messages m ON m.id = tm.message_id AND m.chat_jid = tm.chat_jid
		                 WHERE tm.task_id = t.id AND tm.role IN ('origin', 'evidence')), 0)
		FROM tasks t
		LEFT JOIN task_circles tc ON tc.task_id = t.id
		WHERE t.status IN ('open','in_progress') AND t.review_status != 'rejected'
		  AND t.parent_id IS NULL
		  AND (t.origin_chat_jid = ?1
		       OR tc.circle_id IN (SELECT circle_id FROM circle_members
		                            WHERE member_type = 'group' AND member_ref = ?1))
		ORDER BY t.updated_at DESC
		LIMIT 30`, chatJID)
	if err != nil {
		return []OpenTheme{}
	}
	defer rows.Close()
	out := []OpenTheme{}
	for rows.Next() {
		var t OpenTheme
		var desc, creator string
		if rows.Scan(&t.ID, &t.Title, &desc, &t.ChatJID, &t.AssigneeJID, &creator, &t.LastTS) == nil {
			t.Items = ItemLines(desc)
			switch {
			case me.Is(t.AssigneeJID):
				t.Direction = DirOnMe
			case isClient && creator != "" && !me.Is(creator):
				// In a client chat, somebody else asked and it is not on
				// me: a client's request to the team.
				t.Direction = DirTeamClient
			default:
				t.Direction = DirAskedByMe
			}
			out = append(out, t)
		}
	}
	return out
}

// itemTaken says this message is already behind a task: as its origin or as
// one of its items. Rejected tasks keep their links, so a "no" sticks.
func itemTaken(store *db.Store, chatJID, msgID string) bool {
	var n int
	store.DB.QueryRow(`SELECT COUNT(*) FROM task_messages
		WHERE chat_jid = ? AND message_id = ? AND role IN ('origin', ?)`,
		chatJID, msgID, RoleEvidence).Scan(&n)
	if n > 0 {
		return true
	}
	store.DB.QueryRow(`SELECT COUNT(*) FROM tasks
		WHERE origin_chat_jid = ? AND origin_message_id = ?`, chatJID, msgID).Scan(&n)
	return n > 0
}

// judgeItems asks the model whether each surviving proposal is really work,
// and returns one decision per item.
//
// It fails open: if the judge call errors or answers about the wrong things,
// everything is kept. The alternative — dropping work because a second call
// timed out — loses real tasks silently, and the review queue already exists
// to catch what gets through.
func judgeItems(ctx context.Context, d Deps, chunk Chunk, items []JudgeItem,
	say func(string, ...any)) []bool {

	keep := make([]bool, len(items))
	for i := range keep {
		keep[i] = true
	}
	if len(items) == 0 {
		return keep
	}

	out, err := d.Extractor.Judge(ctx, JudgeInput{Chunk: chunk, Items: items})
	if err != nil {
		say("chunk %d: second opinion unavailable, keeping all %d (%v)",
			chunk.Index, len(items), err)
		return keep
	}
	for _, v := range out.Verdicts {
		if v.Index >= 0 && v.Index < len(keep) {
			keep[v.Index] = v.IsTask
		}
	}
	return keep
}
