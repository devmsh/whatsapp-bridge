package extract_test

import (
	"fmt"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
)

// TestDoneReplyNeedsAWholeDoneWord: a reply to the task's own message closes
// it only when it really says the work is done. "تمام" ("OK") holds "تم",
// and "not done yet" holds "done"; neither is news that the work is finished.
func TestDoneReplyNeedsAWholeDoneWord(t *testing.T) {
	open := []extract.OpenTask{{ID: 7, Title: "جهز العقد", OriginMessageID: "REQ"}}
	cases := []struct {
		text string
		done bool
	}{
		{"تم ✅", true},
		{"تم", true},
		{"خلصت، بعتها للعميل", true},
		{"done", true},
		{"Done, sent it", true},
		{"👍✅", true},
		{"طيب تمام.. خبرني بس يصير في شي", false},
		{"تمام", false},
		{"not done yet", false},
		{"مش جاهز لسا", false},
		{"جاهز؟", false},
		{"is it ready?", false},
		{"رح اخلصه بكرا", false},
		{"already sent the file to Ali", false},
		{"undone", false},
		// Real, from the bridge: progress reported in passing, not done.
		{"https://claude.ai/artifact/x\n\nتم تحديث الملف\nبانتظار الاستراتيجية\nمحتاجين اجتماع للخطوة التالية", false},
		{"تم ارسال الملف للعميل وننتظر رده على البنود", false},
		{"تم ✅ https://example.com/file", true},
	}
	for _, c := range cases {
		lines := []extract.Line{{MessageID: "R", Text: c.text, ReplyTo: "REQ"}}
		got := len(extract.DoneReplies(lines, open)) == 1
		if got != c.done {
			t.Errorf("%q: done = %v, want %v", c.text, got, c.done)
		}
	}
}

// TestTaskMadeThisRunIsClosedLaterInTheSameRun: a first run or a backfill
// reads weeks at once. The task is made from an early chunk and its "done"
// comes days later, in another chunk of the SAME run. The watermark moves past
// that message, so this run is the only chance to see it.
func TestTaskMadeThisRunIsClosedLaterInTheSameRun(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	now := time.Now().Unix() - 10*86400
	seedPeople(t, st, chat)
	storeMsg(t, st, db.Message{
		ID: "REQ", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:  "@966500000001 جهز العقد قبل الخميس",
		Mentions: `["966500000001@s.whatsapp.net"]`, Timestamp: now,
	})
	// A busy chat in between: more messages than one chunk holds.
	for i := 0; i < 40; i++ {
		storeMsg(t, st, db.Message{
			ID: fmt.Sprintf("F%02d", i), ChatJID: chat, Sender: samiJID,
			Content: "صباح الخير يا جماعة", Timestamp: now + 86400 + int64(i)*600,
		})
	}
	// Three days later, in a later chunk of the same run.
	storeMsg(t, st, db.Message{
		ID: "DONE", ChatJID: chat, Sender: saraJID,
		Content: "تم ✅", ReplyToID: "REQ", Timestamp: now + 3*86400,
	})

	model := &fakeModel{respond: func(n int, in extract.ExtractInput) []extract.ProposedTheme {
		for _, l := range in.Chunk.Lines {
			if l.MessageID == "REQ" && !l.Context {
				return []extract.ProposedTheme{theme("العقد", extract.DirAskedByMe,
					item("REQ", "جهز العقد قبل الخميس"))}
			}
		}
		return nil
	}}
	res := run(t, st, model, chat, 0, false)
	if res.NewThemes != 1 {
		t.Fatalf("want one new task, got %d", res.NewThemes)
	}
	if res.Completions != 1 {
		t.Fatalf("the later done reply should close the new task, got %d completions", res.Completions)
	}
	tasks, _ := st.ListTasks("", "")
	if len(tasks) != 1 || tasks[0].Status != "done" {
		t.Fatalf("want the one task done, got %+v", tasks)
	}
}

// TestDirectChatOfTheCircleCanCloseATask: the work is asked for in the team
// group and reported done in a direct chat. The DM is in the same circle, so
// the task is on its open list and the model's answer is accepted.
func TestDirectChatOfTheCircleCanCloseATask(t *testing.T) {
	st := newStore(t)
	group := "team@g.us"
	now := seedChat(t, st, group)
	dm := saraJID
	if err := st.StoreChat(&db.Chat{JID: dm, Name: "Sara Haddad"}); err != nil {
		t.Fatalf("StoreChat: %v", err)
	}
	circle, err := st.CreateCircle("Delivery", "", "")
	if err != nil {
		t.Fatalf("CreateCircle: %v", err)
	}
	st.AddCircleMember(circle.ID, "group", group)
	st.AddCircleMember(circle.ID, "contact", dm)

	task, err := st.CreateTask(&db.Task{
		Title: "جهز العقد", OriginChatJID: group, OriginMessageID: "REQ",
		AssigneeJID: saraJID, ReviewStatus: db.ReviewAccepted,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	st.AddTaskCircle(task.ID, circle.ID)

	// Sami is in the circle too, but it is not his task: his DM must not
	// see it.
	st.AddCircleMember(circle.ID, "contact", samiJID)
	st.StoreChat(&db.Chat{JID: samiJID, Name: "Sami Nasser"})
	storeMsg(t, st, db.Message{ID: "SAMIDONE", ChatJID: samiJID, Sender: samiJID,
		Content: "خلصت", Timestamp: now + 300})
	other := &fakeModel{completions: []extract.ProposedCompletion{{
		TaskID: task.ID, EvidenceID: "#SAMIDONE", Evidence: "خلصت", Confidence: 0.95,
	}}}
	if r := run(t, st, other, samiJID, now, false); r.Completions != 0 {
		t.Fatalf("another member's DM closed the task (%d completions)", r.Completions)
	}

	storeMsg(t, st, db.Message{
		ID: "DMDONE", ChatJID: dm, Sender: saraJID,
		Content: "خلصت العقد وبعتته", Timestamp: now + 600,
	})
	model := &fakeModel{completions: []extract.ProposedCompletion{{
		TaskID: task.ID, EvidenceID: "#DMDONE", Evidence: "خلصت العقد وبعتته", Confidence: 0.9,
	}}}
	res := run(t, st, model, dm, now, false)
	if res.Completions != 1 {
		t.Fatalf("a done message in the circle's DM should close the task, got %d", res.Completions)
	}
	got, _ := st.GetTask(task.ID)
	if got.Status != "done" {
		t.Errorf("status = %q, want done", got.Status)
	}
}

// TestRequestIsNotItsOwnCompletion: now that a task made in this chunk is on
// the open list, the model must not close it on the very message that asked
// for it.
func TestRequestIsNotItsOwnCompletion(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedChat(t, st, chat)
	model := &fakeModel{
		themes: []extract.ProposedTheme{theme("العقد", extract.DirAskedByMe,
			item("REQ", "جهز العقد قبل الخميس"))},
	}
	// The model claims the request itself says it is done.
	model.respond = func(n int, in extract.ExtractInput) []extract.ProposedTheme { return model.themes }
	res := run(t, st, model, chat, 0, false)
	if res.NewThemes != 1 {
		t.Fatalf("want one new task, got %d", res.NewThemes)
	}
	tasks, _ := st.ListTasks("", "")
	model.completions = []extract.ProposedCompletion{{
		TaskID: tasks[0].ID, EvidenceID: "#REQ", Evidence: "جهز العقد قبل الخميس", Confidence: 0.95,
	}}
	// Same run shape again, on a fresh store, with the completion answer set.
	st2 := newStore(t)
	seedChat(t, st2, chat)
	res = run(t, st2, model, chat, 0, false)
	tasks2, _ := st2.ListTasks("", "")
	if len(tasks2) != 1 || tasks2[0].Status == "done" {
		t.Fatalf("the request must not close itself, got %+v (completions %d)", tasks2, res.Completions)
	}
}

// TestManyOpenTasksInOneChat: one chat, three open tasks at once. A "done"
// must close the task it is about, and only that task.
//   - T1 "the contract" (Sara), asked in R1
//   - T2 "the price list" (Sami), asked in R2, with an update U2 linked later
//   - T3 "the site visit" (Sara), asked in R3
//
// LIST is one message that names work for both T1 and T3.
func TestManyOpenTasksInOneChat(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	now := time.Now().Unix() - 7200
	seedPeople(t, st, chat)
	msgs := []db.Message{
		{ID: "R1", Sender: meJID, IsFromMe: true, Content: "سارة جهزي العقد"},
		{ID: "R2", Sender: meJID, IsFromMe: true, Content: "سامي ابعت قائمة الأسعار"},
		{ID: "R3", Sender: meJID, IsFromMe: true, Content: "سارة رتبي زيارة الموقع"},
		{ID: "U2", Sender: samiJID, Content: "قائمة الأسعار عند المحاسب"},
		{ID: "LIST", Sender: meJID, IsFromMe: true, Content: "سارة: العقد + زيارة الموقع قبل الخميس"},
	}
	for i, m := range msgs {
		m.ChatJID = chat
		m.Timestamp = now + int64(i)*60
		storeMsg(t, st, m)
	}
	mk := func(title, origin string) *db.Task {
		tk, err := st.CreateTask(&db.Task{Title: title, OriginChatJID: chat,
			OriginMessageID: origin, ReviewStatus: db.ReviewAccepted})
		if err != nil {
			t.Fatalf("CreateTask: %v", err)
		}
		return tk
	}
	t1, t2, t3 := mk("العقد", "R1"), mk("قائمة الأسعار", "R2"), mk("زيارة الموقع", "R3")
	st.LinkTaskMessage(t2.ID, chat, "U2", "comment")
	st.LinkTaskMessage(t1.ID, chat, "LIST", "comment")
	st.LinkTaskMessage(t3.ID, chat, "LIST", "comment")

	later := now + 3600
	replies := []db.Message{
		// Reply to T2's UPDATE, not to where it was asked: still T2.
		{ID: "D2", Sender: samiJID, Content: "تم ✅", ReplyToID: "U2"},
		// A bare "done" with no reply: code cannot tell which task.
		{ID: "BARE", Sender: saraJID, Content: "done"},
		// A reply to the shared list: T1 or T3? Code must not guess.
		{ID: "DLIST", Sender: saraJID, Content: "خلصت", ReplyToID: "LIST"},
		// "OK" to the site visit is not done.
		{ID: "OK3", Sender: saraJID, Content: "تمام", ReplyToID: "R3"},
	}
	for i, m := range replies {
		m.ChatJID = chat
		m.Timestamp = later + int64(i)*60
		storeMsg(t, st, m)
	}

	res := run(t, st, &fakeModel{}, chat, later-1, false)
	status := func(tk *db.Task) string { g, _ := st.GetTask(tk.ID); return g.Status }
	if status(t2) != "done" {
		t.Errorf("T2 should be done: the reply answers its update")
	}
	if status(t1) == "done" || status(t3) == "done" {
		t.Errorf("T1 and T3 must stay open: T1=%s T3=%s", status(t1), status(t3))
	}
	if res.Completions != 1 {
		t.Errorf("want exactly one completion, got %d", res.Completions)
	}

	// The model, which reads the words, may settle the shared list: it says
	// the contract is done. Only T1 closes.
	model := &fakeModel{completions: []extract.ProposedCompletion{{
		TaskID: t1.ID, EvidenceID: "#DLIST", Evidence: "خلصت", Confidence: 0.9,
	}}}
	st.DB.Exec(`DELETE FROM chat_extraction_state WHERE chat_jid = ?`, chat)
	run(t, st, model, chat, later-1, false)
	if status(t1) != "done" || status(t3) == "done" {
		t.Errorf("only T1 should close: T1=%s T3=%s", status(t1), status(t3))
	}
}
