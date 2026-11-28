package extract_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
)

// fakeModel returns whatever it is told to, so the pipeline can be tested
// without a model. This is the payoff of the port: every stage around the
// judgement call is exercised deterministically.
type fakeModel struct {
	// themes is returned on every call, unless respond is set.
	themes []extract.ProposedTheme
	// respond answers call n (from 1) and can read the open themes it was given.
	respond     func(n int, in extract.ExtractInput) []extract.ProposedTheme
	completions []extract.ProposedCompletion
	calls       int
	inputs      []extract.ExtractInput
	// failOn makes call n (from 1) fail, like a model that timed out.
	failOn int
	// rejectTitles are the titles the second opinion says are not worth it.
	rejectTitles map[string]bool
	judged       int
	// checked are the inputs of every completion call; complete, when set,
	// answers them instead of completions.
	checked  []extract.CompletionInput
	complete func(in extract.CompletionInput) []extract.ProposedCompletion
}

func (f *fakeModel) Name() string { return "fake:test" }

func (f *fakeModel) Extract(_ context.Context, in extract.ExtractInput) (extract.ExtractOutput, error) {
	f.calls++
	f.inputs = append(f.inputs, in)
	if f.failOn == f.calls {
		return extract.ExtractOutput{}, errAsking
	}
	if f.respond != nil {
		return extract.ExtractOutput{Themes: f.respond(f.calls, in)}, nil
	}
	return extract.ExtractOutput{Themes: f.themes}, nil
}

func (f *fakeModel) Judge(_ context.Context, in extract.JudgeInput) (extract.JudgeOutput, error) {
	f.judged++
	var out extract.JudgeOutput
	for i, it := range in.Items {
		out.Verdicts = append(out.Verdicts, extract.JudgeVerdict{
			Index: i, IsTask: !f.rejectTitles[it.Title],
		})
	}
	return out, nil
}

func (f *fakeModel) CheckCompletion(_ context.Context, in extract.CompletionInput) (extract.CompletionOutput, error) {
	f.checked = append(f.checked, in)
	if f.complete != nil {
		return extract.CompletionOutput{Completions: f.complete(in)}, nil
	}
	return extract.CompletionOutput{Completions: f.completions}, nil
}

const (
	meJID   = "966500000009@s.whatsapp.net"
	saraJID = "966500000001@s.whatsapp.net"
	samiJID = "966500000002@s.whatsapp.net"
)

// seedPeople stores the account owner, Sara and Sami, and makes the chat.
func seedPeople(t *testing.T, st *db.Store, chat string) {
	t.Helper()
	if err := st.StoreChat(&db.Chat{JID: chat, Name: "Delivery team"}); err != nil {
		t.Fatalf("StoreChat: %v", err)
	}
	if err := st.PutSyncState(db.OwnJIDKey, meJID); err != nil {
		t.Fatalf("PutSyncState: %v", err)
	}
	st.PutSyncState("intro_own_name", "Mohammed Shurrab")
	for _, c := range []db.Contact{
		{JID: saraJID, Phone: "966500000001", Name: "Sara Haddad"},
		{JID: samiJID, Phone: "966500000002", Name: "Sami Nasser"},
	} {
		cc := c
		if err := st.StoreContact(&cc); err != nil {
			t.Fatalf("StoreContact: %v", err)
		}
		if strings.HasSuffix(chat, "@g.us") {
			if err := st.StoreGroupParticipant(&db.GroupParticipant{
				GroupJID: chat, JID: cc.JID, Phone: cc.Phone,
			}); err != nil {
				t.Fatalf("StoreGroupParticipant: %v", err)
			}
		}
	}
}

func storeMsg(t *testing.T, st *db.Store, m db.Message) {
	t.Helper()
	if err := st.StoreMessage(&m); err != nil {
		t.Fatalf("StoreMessage: %v", err)
	}
}

// seedChat: in a group, the account owner asks Sara (by mention) to prepare
// the contract before Thursday.
func seedChat(t *testing.T, st *db.Store, chat string) int64 {
	t.Helper()
	now := time.Now().Unix() - 3600
	seedPeople(t, st, chat)
	storeMsg(t, st, db.Message{
		ID: "REQ", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:  "@966500000001 جهز العقد قبل الخميس",
		Mentions: `["966500000001@s.whatsapp.net"]`, Timestamp: now,
	})
	return now
}

func theme(title, dir string, items ...extract.ProposedItem) extract.ProposedTheme {
	return extract.ProposedTheme{
		Title: title, Direction: dir, OwnerText: "unknown",
		PriorityHint: "normal", Confidence: 0.9, Items: items,
	}
}

func item(id, quote string) extract.ProposedItem {
	return extract.ProposedItem{Text: quote, EvidenceID: "#" + id, Evidence: quote}
}

func run(t *testing.T, st *db.Store, model extract.Extractor, chat string, since int64, dry bool) extract.Result {
	t.Helper()
	res, err := extract.Run(context.Background(),
		extract.Deps{Store: st, Extractor: model, Loc: riyadh(t), DryRun: dry},
		extract.RunSpec{ChatJID: chat, Since: since, RunID: "run"}, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

// TestRunEndToEnd walks a request from me through every stage: the model
// proposes a theme, code verifies the quote, confirms "asked by me", resolves
// the owner from the mention and the date from the message's own timestamp,
// then writes ONE task awaiting review.
func TestRunEndToEnd(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	sent := seedChat(t, st, chat)

	th := theme("العقد", extract.DirAskedByMe, item("REQ", "جهز العقد قبل الخميس"))
	th.DueText = "الخميس"
	th.PriorityHint = "high"
	model := &fakeModel{themes: []extract.ProposedTheme{th}}

	res := run(t, st, model, chat, 0, false)
	if res.Verified != 1 || len(res.Tasks) != 1 {
		t.Fatalf("expected one theme, got verified=%d tasks=%d rejections=%v",
			res.Verified, len(res.Tasks), res.Rejections)
	}

	task := res.Tasks[0]
	if task.ReviewStatus != db.ReviewPending {
		t.Errorf("an extracted theme must wait for review, got %q", task.ReviewStatus)
	}
	if task.Evidence == "" {
		t.Errorf("the evidence quote is what makes review quick; it must be stored")
	}
	if task.Engine != "fake:test" {
		t.Errorf("engine = %q, want the extractor's name", task.Engine)
	}
	if task.AssigneeJID != saraJID {
		t.Errorf("owner should come from the mention, got %q", task.AssigneeJID)
	}
	if task.CreatorJID != meJID {
		t.Errorf("creator should be me, got %q", task.CreatorJID)
	}
	if stored, _ := st.GetTask(task.ID); stored == nil || stored.Kind != db.KindAskedByMe {
		t.Errorf("the direction must be stored as the kind, got %+v", stored)
	}
	if task.Description != "- جهز العقد قبل الخميس" {
		t.Errorf("description should list the items, got %q", task.Description)
	}
	if task.Priority != "high" {
		t.Errorf("priority = %q, want high", task.Priority)
	}
	if task.DueAt == 0 {
		t.Fatalf("a named weekday is a resolvable date")
	}
	if d := time.Unix(task.DueAt, 0).In(riyadh(t)); d.Weekday() != time.Thursday {
		t.Errorf("due %s, want a Thursday", d.Weekday())
	}
	if task.DueAt <= sent {
		t.Errorf("the due date must be after the message that asked for it")
	}

	links, err := st.GetTaskMessages(task.ID)
	if err != nil {
		t.Fatalf("GetTaskMessages: %v", err)
	}
	var hasOrigin, hasEvidence bool
	for _, l := range links {
		if l.Role == "origin" && l.MessageID == "REQ" {
			hasOrigin = true
		}
		if l.Role == extract.RoleEvidence && l.MessageID == "REQ" {
			hasEvidence = true
		}
	}
	if !hasOrigin || !hasEvidence {
		t.Errorf("origin and evidence links expected, got %+v", links)
	}
}

// (a) A request between two other people is not mine and not asked by me.
func TestRequestBetweenOthersIsDropped(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedPeople(t, st, chat)
	storeMsg(t, st, db.Message{
		ID: "X1", ChatJID: chat, Sender: samiJID,
		Content:  "@966500000001 جهز العقد قبل الخميس",
		Mentions: `["966500000001@s.whatsapp.net"]`, Timestamp: time.Now().Unix() - 60,
	})

	// Even when the model claims it is on me.
	model := &fakeModel{themes: []extract.ProposedTheme{
		theme("العقد", extract.DirOnMe, item("X1", "جهز العقد قبل الخميس")),
	}}
	res := run(t, st, model, chat, 0, false)
	if res.Verified != 0 {
		t.Fatalf("work between other people must be dropped, kept %d", res.Verified)
	}
	if res.Rejections[extract.RejectNotMine] != 1 {
		t.Errorf("want one not_mine rejection, got %v", res.Rejections)
	}
	if tasks, _ := st.ListTasks("", ""); len(tasks) != 0 {
		t.Errorf("%d task(s) were written", len(tasks))
	}
}

// (b) A request from me with a named owner is asked_by_me, assigned to them.
func TestRequestFromMeIsAskedByMe(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedChat(t, st, chat)

	// The model gets the direction wrong; code must still say asked_by_me.
	model := &fakeModel{themes: []extract.ProposedTheme{
		theme("العقد", "", item("REQ", "جهز العقد قبل الخميس")),
	}}
	res := run(t, st, model, chat, 0, false)
	if len(res.Tasks) != 1 {
		t.Fatalf("want one task, got %d (%v)", len(res.Tasks), res.Rejections)
	}
	if res.Tasks[0].AssigneeJID != saraJID {
		t.Errorf("assignee = %q, want Sara", res.Tasks[0].AssigneeJID)
	}
	for _, o := range res.Outcomes {
		if o.Kept && o.Direction != extract.DirAskedByMe {
			t.Errorf("direction = %q, want asked_by_me", o.Direction)
		}
	}
}

// (c) In a one-to-one chat, a request from the other person is on me.
func TestDMRequestToMeIsOnMe(t *testing.T) {
	st := newStore(t)
	chat := saraJID
	seedPeople(t, st, chat)
	storeMsg(t, st, db.Message{
		ID: "D1", ChatJID: chat, Sender: saraJID,
		Content: "ممكن تراجع العرض وترسل ملاحظاتك قبل الأحد", Timestamp: time.Now().Unix() - 60,
	})

	model := &fakeModel{themes: []extract.ProposedTheme{
		theme("مراجعة العرض", extract.DirAskedByMe,
			item("D1", "ممكن تراجع العرض وترسل ملاحظاتك قبل الأحد")),
	}}
	res := run(t, st, model, chat, 0, false)
	if len(res.Tasks) != 1 {
		t.Fatalf("want one task, got %d (%v)", len(res.Tasks), res.Rejections)
	}
	task := res.Tasks[0]
	if task.AssigneeJID != meJID {
		t.Errorf("assignee = %q, want me", task.AssigneeJID)
	}
	if task.CreatorJID != saraJID {
		t.Errorf("creator = %q, want Sara who asked", task.CreatorJID)
	}
	for _, o := range res.Outcomes {
		if o.Kept && o.Direction != extract.DirOnMe {
			t.Errorf("direction = %q, want on_me", o.Direction)
		}
	}
}

// (d) Two chunks about the same work end as ONE task with items from both:
// the second chunk is shown the theme the first one made, and adds to it.
func TestTwoChunksGrowOneTheme(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedPeople(t, st, chat)
	start := time.Now().Unix() - 7200
	storeMsg(t, st, db.Message{
		ID: "A1", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:  "@966500000001 حدثي أرقام عرض المستثمرين لو سمحتي",
		Mentions: `["966500000001@s.whatsapp.net"]`, Timestamp: start,
	})
	// Enough chatter to push the second ask into a second chunk.
	for i := 0; i < 30; i++ {
		storeMsg(t, st, db.Message{
			ID: fmt.Sprintf("F%02d", i), ChatJID: chat, Sender: samiJID,
			Content: "صباح الخير للجميع", Timestamp: start + int64(10+i),
		})
	}
	storeMsg(t, st, db.Message{
		ID: "A2", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:  "@966500000001 وضيفي شريحة الفريق في نفس العرض",
		Mentions: `["966500000001@s.whatsapp.net"]`, Timestamp: start + 100,
	})

	model := &fakeModel{respond: func(n int, in extract.ExtractInput) []extract.ProposedTheme {
		for _, l := range in.Chunk.Lines {
			if l.Context {
				continue
			}
			switch l.MessageID {
			case "A1":
				return []extract.ProposedTheme{theme("عرض المستثمرين", extract.DirAskedByMe,
					item("A1", "حدثي أرقام عرض المستثمرين لو سمحتي"))}
			case "A2":
				if len(in.OpenThemes) == 0 {
					return nil
				}
				th := theme("شريحة الفريق", extract.DirAskedByMe,
					item("A2", "وضيفي شريحة الفريق في نفس العرض"))
				th.ThemeID = in.OpenThemes[0].ID
				return []extract.ProposedTheme{th}
			}
		}
		return nil
	}}

	res := run(t, st, model, chat, 0, false)
	if res.Chunks < 2 {
		t.Fatalf("the test needs two chunks, got %d", res.Chunks)
	}
	tasks, _ := st.ListTasks("", "")
	if len(tasks) != 1 {
		t.Fatalf("want ONE task, got %d (new=%d attached=%d rej=%v)",
			len(tasks), res.NewThemes, res.Attached, res.Rejections)
	}
	if res.Attached != 1 {
		t.Errorf("the second chunk should attach by theme_id, attached=%d", res.Attached)
	}
	got, _ := st.GetTask(tasks[0].ID)
	if items := extract.ItemLines(got.Description); len(items) != 2 {
		t.Errorf("want 2 items in the description, got %q", got.Description)
	}
	links, _ := st.GetTaskMessages(got.ID)
	ev := 0
	for _, l := range links {
		if l.Role == extract.RoleEvidence {
			ev++
		}
	}
	if ev != 2 {
		t.Errorf("want 2 evidence links, got %d (%+v)", ev, links)
	}
	if got.ReviewStatus != db.ReviewPending {
		t.Errorf("review status changed to %q", got.ReviewStatus)
	}
}

// (e) A theme_id the model was not given is never used to attach. A different
// title makes it a new theme; the other task is left alone.
func TestUnknownThemeIDIsNotAttached(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedChat(t, st, chat)

	// A task in ANOTHER chat, so it is not in the list the model is shown.
	other, err := st.CreateTask(&db.Task{
		Title: "something else entirely", OriginChatJID: "other@g.us",
		Description: "- old item", ReviewStatus: db.ReviewPending,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	th := theme("العقد", extract.DirAskedByMe, item("REQ", "جهز العقد قبل الخميس"))
	th.ThemeID = other.ID
	model := &fakeModel{themes: []extract.ProposedTheme{th}}
	res := run(t, st, model, chat, 0, false)

	if res.Rejections[extract.RejectUnknownTheme] != 1 {
		t.Errorf("an unknown theme_id should be noted, got %v", res.Rejections)
	}
	if res.NewThemes != 1 || res.Attached != 0 {
		t.Errorf("want a new theme, got new=%d attached=%d", res.NewThemes, res.Attached)
	}
	got, _ := st.GetTask(other.ID)
	if got.Description != "- old item" {
		t.Errorf("the other task was changed: %q", got.Description)
	}
	links, _ := st.GetTaskMessages(other.ID)
	for _, l := range links {
		if l.MessageID == "REQ" {
			t.Errorf("the message was linked to a task it does not belong to")
		}
	}
}

// TestRunIsIdempotent is the contract that makes a background schedule safe:
// running twice over the same conversation must not create the work twice.
func TestRunIsIdempotent(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedChat(t, st, chat)

	model := &fakeModel{themes: []extract.ProposedTheme{
		theme("العقد", extract.DirAskedByMe, item("REQ", "جهز العقد قبل الخميس")),
	}}

	if first := run(t, st, model, chat, 0, false); first.Verified != 1 {
		t.Fatalf("first run should find the theme, got %d", first.Verified)
	}
	// A second run with the watermark in place sees nothing new at all.
	if second := run(t, st, model, chat, 0, false); second.Verified != 0 {
		t.Errorf("second run kept %d more theme(s)", second.Verified)
	}
	// And even ignoring the watermark, the same message cannot be an item
	// twice — which is what protects a manual re-run over old messages.
	if third := run(t, st, model, chat, 1, false); third.Verified != 0 {
		t.Errorf("re-reading old messages kept %d duplicate(s)", third.Verified)
	}
	all, _ := st.ListTasks("", "")
	if len(all) != 1 {
		t.Errorf("ended with %d tasks, want exactly 1", len(all))
	}
}

// TestRunRefusesExcludedChats — hidden, archived and deleted chats are never
// read by anything. Checked here rather than trusted from upstream.
func TestRunRefusesExcludedChats(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedChat(t, st, chat)
	if err := st.SetChatArchived(chat, true); err != nil {
		t.Fatalf("SetChatArchived: %v", err)
	}
	_, err := extract.Run(context.Background(),
		extract.Deps{Store: st, Extractor: &fakeModel{}, Loc: riyadh(t)},
		extract.RunSpec{ChatJID: chat}, nil)
	if err == nil {
		t.Fatalf("an archived chat must not be read")
	}
}

// TestDryRunWritesNothing keeps the evaluation command from filling the task
// list with the mistakes it is measuring.
func TestDryRunWritesNothing(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedChat(t, st, chat)

	model := &fakeModel{themes: []extract.ProposedTheme{
		theme("العقد", extract.DirAskedByMe, item("REQ", "جهز العقد قبل الخميس")),
	}}
	res := run(t, st, model, chat, 0, true)
	if res.Verified != 1 {
		t.Errorf("a dry run still measures: verified = %d, want 1", res.Verified)
	}
	if tasks, _ := st.ListTasks("", ""); len(tasks) != 0 {
		t.Errorf("a dry run wrote %d task(s)", len(tasks))
	}
	// And it leaves the watermark alone, so a real run still covers this.
	if res2 := run(t, st, model, chat, 0, true); res2.Verified != 1 {
		t.Errorf("a dry run must not move the watermark")
	}
}

// TestDoneReplyClosesTaskWithoutAModel — a reply to a task's own origin saying
// "تم" admits no doubt, and spending a model call on it would only introduce
// some.
func TestDoneReplyClosesTaskWithoutAModel(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	now := seedChat(t, st, chat)

	task, err := st.CreateTask(&db.Task{
		Title: "جهز العقد", OriginChatJID: chat, OriginMessageID: "REQ",
		ReviewStatus: db.ReviewAccepted,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	storeMsg(t, st, db.Message{
		ID: "DONE", ChatJID: chat, Sender: saraJID,
		Content: "تم ✅", ReplyToID: "REQ", Timestamp: now + 60,
	})

	res := run(t, st, &fakeModel{}, chat, now, false)
	if res.Completions != 1 {
		t.Fatalf("the done reply should close the task, got %d completions", res.Completions)
	}
	got, _ := st.GetTask(task.ID)
	if got.Status != "done" {
		t.Errorf("status = %q, want done", got.Status)
	}
}

// TestSecondOpinionCanDropATheme — code checks everything code can check, and
// what survives is still a judgement call: is it worth a reminder in a week?
func TestSecondOpinionCanDropATheme(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedChat(t, st, chat)

	model := &fakeModel{
		themes: []extract.ProposedTheme{
			theme("العقد", extract.DirAskedByMe, item("REQ", "جهز العقد قبل الخميس")),
		},
		rejectTitles: map[string]bool{"العقد": true},
	}
	res := run(t, st, model, chat, 0, false)
	if model.judged == 0 {
		t.Fatalf("the second opinion was never asked")
	}
	if res.Verified != 0 {
		t.Errorf("the judge said no; %d theme(s) were kept anyway", res.Verified)
	}
	if res.Rejections[extract.RejectNotWork] != 1 {
		t.Errorf("the rejection should be recorded as not_work, got %v", res.Rejections)
	}
	if tasks, _ := st.ListTasks("", ""); len(tasks) != 0 {
		t.Errorf("%d task(s) were written", len(tasks))
	}
}

// TestSecondOpinionFailsOpen — losing real work because a second model call
// broke is worse than letting a doubtful theme reach a review queue that
// exists precisely to catch it.
func TestSecondOpinionFailsOpen(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedChat(t, st, chat)

	model := &brokenJudge{fakeModel{themes: []extract.ProposedTheme{
		theme("العقد", extract.DirAskedByMe, item("REQ", "جهز العقد قبل الخميس")),
	}}}
	if res := run(t, st, model, chat, 0, false); res.Verified != 1 {
		t.Errorf("a broken judge must not swallow the theme, got %d", res.Verified)
	}
}

type brokenJudge struct{ fakeModel }

func (b *brokenJudge) Judge(context.Context, extract.JudgeInput) (extract.JudgeOutput, error) {
	return extract.JudgeOutput{}, errAsking
}

var errAsking = errors.New("model unreachable")

const aliJID = "966500000003@s.whatsapp.net"

// Point 2: with theme_id 0, a title match attaches only to a theme of the
// same chat, the same direction and the same owner. My request to Ali never
// lands on my own theme or on Sara's.
func TestTitleAttachKeepsDirectionAndOwner(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedPeople(t, st, chat)
	ali := db.Contact{JID: aliJID, Phone: "966500000003", Name: "Ali Omar"}
	st.StoreContact(&ali)
	st.StoreGroupParticipant(&db.GroupParticipant{GroupJID: chat, JID: aliJID, Phone: ali.Phone})

	mine, _ := st.CreateTask(&db.Task{Title: "عقد الصيانة", OriginChatJID: chat,
		AssigneeJID: meJID, Description: "- mine", ReviewStatus: db.ReviewPending})
	saras, _ := st.CreateTask(&db.Task{Title: "عقد الصيانة", OriginChatJID: chat,
		AssigneeJID: saraJID, Description: "- sara", ReviewStatus: db.ReviewPending})

	storeMsg(t, st, db.Message{
		ID: "ALI", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:  "@966500000003 جهز عقد الصيانة قبل الخميس",
		Mentions: `["966500000003@s.whatsapp.net"]`, Timestamp: time.Now().Unix() - 60,
	})
	model := &fakeModel{themes: []extract.ProposedTheme{
		theme("عقد الصيانة", extract.DirAskedByMe, item("ALI", "جهز عقد الصيانة قبل الخميس")),
	}}
	res := run(t, st, model, chat, 0, false)
	if res.NewThemes != 1 || res.Attached != 0 {
		t.Fatalf("want a new theme for Ali, got new=%d attached=%d (%v)",
			res.NewThemes, res.Attached, res.Rejections)
	}
	if res.Tasks[0].AssigneeJID != aliJID {
		t.Errorf("assignee = %q, want Ali", res.Tasks[0].AssigneeJID)
	}
	for _, id := range []int64{mine.ID, saras.ID} {
		got, _ := st.GetTask(id)
		if len(extract.ItemLines(got.Description)) != 1 {
			t.Errorf("task %d got new items: %q", id, got.Description)
		}
	}
}

// Point 3: a theme closed by a done reply in chunk 1 gets no items in a later
// chunk, even when the model gives its id.
func TestClosedThemeGetsNoItems(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedPeople(t, st, chat)
	start := time.Now().Unix() - 7200
	storeMsg(t, st, db.Message{
		ID: "REQ", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:  "@966500000001 جهزي العقد قبل الخميس",
		Mentions: `["966500000001@s.whatsapp.net"]`, Timestamp: start - 100,
	})
	old, _ := st.CreateTask(&db.Task{Title: "العقد", OriginChatJID: chat, OriginMessageID: "REQ",
		AssigneeJID: saraJID, Description: "- جهزي العقد", ReviewStatus: db.ReviewAccepted})

	storeMsg(t, st, db.Message{
		ID: "DONE", ChatJID: chat, Sender: saraJID, Content: "تم ✅", ReplyToID: "REQ", Timestamp: start,
	})
	for i := 0; i < 60; i++ {
		storeMsg(t, st, db.Message{
			ID: fmt.Sprintf("F%02d", i), ChatJID: chat, Sender: samiJID,
			Content: "@966500000001 صباح الخير", Mentions: `["966500000001@s.whatsapp.net"]`,
			Timestamp: start + int64(10+i),
		})
	}
	storeMsg(t, st, db.Message{
		ID: "A3", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:  "@966500000001 وأضيفي بند الضمان في العقد",
		Mentions: `["966500000001@s.whatsapp.net"]`, Timestamp: start + 200,
	})

	model := &fakeModel{respond: func(n int, in extract.ExtractInput) []extract.ProposedTheme {
		for _, l := range in.Chunk.Lines {
			if l.MessageID == "A3" && !l.Context {
				th := theme("العقد", extract.DirAskedByMe, item("A3", "وأضيفي بند الضمان في العقد"))
				th.ThemeID = old.ID
				return []extract.ProposedTheme{th}
			}
		}
		return nil
	}}
	res := run(t, st, model, chat, start-1, false)
	if res.Chunks < 3 {
		t.Fatalf("the test needs three chunks, got %d", res.Chunks)
	}
	got, _ := st.GetTask(old.ID)
	if got.Status != "done" {
		t.Fatalf("the done reply should close the theme, status %q", got.Status)
	}
	if got.Description != "- جهزي العقد" {
		t.Errorf("a closed theme got items: %q", got.Description)
	}
	if res.Attached != 0 || res.NewThemes != 1 {
		t.Errorf("want the item in a new theme, got new=%d attached=%d", res.NewThemes, res.Attached)
	}

	// And the write itself refuses a closed theme.
	v := extract.Verified{Task: extract.ProposedTask{Title: "x"}, Line: extract.Line{MessageID: "ZZ"}}
	_, err := extract.AppendToTheme(st, extract.RunMeta{ChatJID: chat},
		extract.KeptTheme{AttachTo: old.ID, Items: []extract.Verified{v}})
	if !errors.Is(err, extract.ErrThemeClosed) {
		t.Errorf("AppendToTheme on a done theme: err = %v, want ErrThemeClosed", err)
	}
}

// Point 4: a failed chunk stops the run, so the watermark never passes
// messages nobody read.
func TestFailedChunkStopsTheRun(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedPeople(t, st, chat)
	start := time.Now().Unix() - 7200
	var lastTS int64
	for i := 0; i < 70; i++ {
		lastTS = start + int64(i)
		storeMsg(t, st, db.Message{
			ID: fmt.Sprintf("M%02d", i), ChatJID: chat, Sender: samiJID,
			Content: "@966500000001 صباح الخير", Mentions: `["966500000001@s.whatsapp.net"]`,
			Timestamp: lastTS,
		})
	}
	model := &fakeModel{failOn: 2}
	res := run(t, st, model, chat, 0, false)
	if res.Chunks < 3 {
		t.Fatalf("the test needs three chunks, got %d", res.Chunks)
	}
	if model.calls != 2 {
		t.Errorf("the run should stop at the failed chunk, made %d calls", model.calls)
	}
	if res.FailedChunks != 1 {
		t.Errorf("FailedChunks = %d, want 1", res.FailedChunks)
	}
	var wm int64
	st.DB.QueryRow(`SELECT COALESCE(last_msg_ts,0) FROM chat_extraction_state
		WHERE chat_jid = ?`, chat).Scan(&wm)
	if wm == 0 || wm >= lastTS {
		t.Errorf("watermark %d should stop after chunk 1 (last message %d)", wm, lastTS)
	}

	// The next run starts again right after the watermark.
	model2 := &fakeModel{}
	run(t, st, model2, chat, 0, false)
	if len(model2.inputs) == 0 {
		t.Fatalf("the next run read nothing")
	}
	for _, l := range model2.inputs[0].Chunk.Lines {
		if !l.Context && l.TS <= wm {
			t.Errorf("the next run re-read a message before the watermark")
		}
	}
	if first := model2.inputs[0].Chunk.Lines[0].TS; first != wm+1 {
		t.Errorf("the next run should start at %d, started at %d", wm+1, first)
	}
}

// Point 5: a theme that mixes "on me" and "asked by me" items is split, so
// each part has the right assignee.
func TestMixedThemeIsSplitByDirection(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedPeople(t, st, chat)
	now := time.Now().Unix() - 600
	storeMsg(t, st, db.Message{
		ID: "ASK", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:  "@966500000001 جهزي أرقام الميزانية للربع القادم",
		Mentions: `["966500000001@s.whatsapp.net"]`, Timestamp: now,
	})
	storeMsg(t, st, db.Message{
		ID: "TOME", ChatJID: chat, Sender: samiJID,
		Content:  "@966500000009 راجع خطة الميزانية قبل الخميس لو سمحت",
		Mentions: `["966500000009@s.whatsapp.net"]`, Timestamp: now + 60,
	})
	model := &fakeModel{themes: []extract.ProposedTheme{
		theme("الميزانية", extract.DirAskedByMe,
			item("ASK", "جهزي أرقام الميزانية للربع القادم"),
			item("TOME", "راجع خطة الميزانية قبل الخميس لو سمحت")),
	}}
	res := run(t, st, model, chat, 0, false)
	if len(res.Tasks) != 2 {
		t.Fatalf("want the theme split in 2 tasks, got %d (%v)", len(res.Tasks), res.Rejections)
	}
	got := map[string]bool{}
	for _, tk := range res.Tasks {
		got[tk.AssigneeJID] = true
		if len(extract.ItemLines(tk.Description)) != 1 {
			t.Errorf("each part should hold one item, got %q", tk.Description)
		}
	}
	if !got[saraJID] || !got[meJID] {
		t.Errorf("want one task for Sara and one for me, got %v", got)
	}
}
