package extract_test

import (
	"context"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
)

// The real case (task 397, 25 Nov 2026): Ali sends comments on a proposal in
// a DM. I say I will edit it and send the new version. Half an hour later I
// send the PDF, then post the same PDF in a group. Nobody writes "done":
// the work is done by sending the file. These tests rebuild that case.

const (
	aliDM   = "966500000003@s.whatsapp.net"
	aliLID   = "77700000003"
	myLID    = "88800000009"
	docText  = "[document:Agentic-Workspace-Proposal.pdf]"
	taskName = "تعديل Ministry Workspace Proposal وإرسال النسخة المعدلة"
)

// seedAli stores me (with my LID), Ali, and the DM with Ali.
func seedAli(t *testing.T, st *db.Store) {
	t.Helper()
	seedPeople(t, st, aliDM)
	for _, c := range []db.Contact{
		{JID: meJID, Phone: "966500000009", LID: myLID, Name: "Mohammed Shurrab"},
		{JID: aliDM, Phone: "966500000003", LID: aliLID, Name: "Ali Kamal"},
	} {
		cc := c
		if err := st.StoreContact(&cc); err != nil {
			t.Fatalf("StoreContact: %v", err)
		}
	}
}

// seedProposalDM writes the DM: Ali's comments, my promise, then the file
// and the words after it.
func seedProposalDM(t *testing.T, st *db.Store) int64 {
	t.Helper()
	now := time.Now().Unix() - 3*86400
	for _, m := range []db.Message{
		{ID: "ASK", Sender: aliDM, Content: "بدل MINISTRY WORKSPACE خليها Agentic Workspace", Timestamp: now},
		{ID: "REQ", Sender: meJID, IsFromMe: true, Content: "ابعتلي اي تعديلات إضافية، بعدلهم وبرسلك النسخة المعدلة", Timestamp: now + 40},
		{ID: "NOTE", Sender: aliDM, Content: "this figure is nice but better with numbering", Timestamp: now + 500},
		{ID: "DOC", Sender: meJID, IsFromMe: true, Content: docText, MediaType: "document", Timestamp: now + 1900},
		{ID: "NEXT", Sender: meJID, IsFromMe: true, Content: "اعطيها مراجعة تانية بعد إذنك", Timestamp: now + 1903},
		{ID: "HI", Sender: aliDM, Content: "صباح الخير", Timestamp: now + 4000},
	} {
		m.ChatJID = aliDM
		storeMsg(t, st, m)
	}
	return now
}

// deliveredFile answers like a model that counts the sent file: it closes
// the task when the file line is in the slice and not just context.
func deliveredFile(in extract.CompletionInput) []extract.ProposedCompletion {
	for _, l := range in.Chunk.Lines {
		if l.MediaType != "document" || l.Context {
			continue
		}
		for _, o := range in.Open {
			if o.Title == taskName {
				return []extract.ProposedCompletion{{TaskID: o.ID, EvidenceID: "#" + l.MessageID,
					Evidence: l.Text, Confidence: 0.9}}
			}
		}
	}
	return nil
}

// sawLine says a completion call was given the line, not as context.
func sawLine(m *fakeModel, id string) bool {
	for _, in := range m.checked {
		for _, l := range in.Chunk.Lines {
			if l.MessageID == id && !l.Context {
				return true
			}
		}
	}
	return false
}

// TestSentFileClosesTaskInTheSameRun: the task is made from my promise, and
// the file I send later in the same run reaches the completion check and
// closes it.
func TestSentFileClosesTaskInTheSameRun(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	seedProposalDM(t, st)
	model := &fakeModel{complete: deliveredFile}
	model.respond = func(n int, in extract.ExtractInput) []extract.ProposedTheme {
		for _, l := range in.Chunk.Lines {
			if l.MessageID == "REQ" && !l.Context {
				return []extract.ProposedTheme{theme(taskName, extract.DirOnMe,
					item("REQ", "بعدلهم وبرسلك النسخة المعدلة"))}
			}
		}
		return nil
	}
	res := run(t, st, model, aliDM, 0, false)
	if res.NewThemes != 1 {
		t.Fatalf("want one new task, got %d", res.NewThemes)
	}
	if !sawLine(model, "DOC") {
		t.Fatal("the sent file never reached the completion check")
	}
	tasks, _ := st.ListTasks("", "")
	if len(tasks) != 1 || tasks[0].Status != "done" {
		t.Fatalf("the sent file should close the task, got %+v (completions %d)", tasks, res.Completions)
	}
}

// openProposalTask is task 397 as it is in the database: made in the DM
// with Ali, on me, and in no circle.
func openProposalTask(t *testing.T, st *db.Store, originChat string) *db.Task {
	t.Helper()
	tk, err := st.CreateTask(&db.Task{
		Title: taskName, OriginChatJID: originChat, OriginMessageID: "REQ",
		AssigneeJID: meJID, CreatorJID: meJID, ReviewStatus: db.ReviewAccepted,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	return tk
}

// TestRecheckSeesTheSentFile: the recheck sends the model only lines that
// could close a task. A sent file and the words just after it must be
// among them; small talk must not.
func TestRecheckSeesTheSentFile(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	seedProposalDM(t, st)
	tk := openProposalTask(t, st, aliDM)

	model := &fakeModel{complete: deliveredFile}
	d := extract.Deps{Store: st, Extractor: model, Loc: riyadh(t)}
	res, err := extract.RecheckCompletions(context.Background(), d, aliDM, 0)
	if err != nil {
		t.Fatalf("RecheckCompletions: %v", err)
	}
	if !sawLine(model, "DOC") || !sawLine(model, "NEXT") {
		t.Fatalf("the file line and the words after it must reach the model (asked %d)", res.Asked)
	}
	if sawLine(model, "HI") {
		t.Error("small talk was sent to the model")
	}
	if len(res.Completions) != 1 {
		t.Fatalf("want one completion, got %+v", res.Completions)
	}
	got, _ := st.GetTask(tk.ID)
	if got.Status != "done" {
		t.Errorf("status = %q, want done", got.Status)
	}
}

// TestGroupWithTheOtherPersonWatchesTheTask: a task with no circle, made in
// a DM with Ali, is on the open list of a group where Ali and I both are,
// and not of a group without Ali. The file posted in that group closes it.
// Ali's DM is in its LID form and I am listed only by my LID, so both id
// forms are checked.
func TestGroupWithTheOtherPersonWatchesTheTask(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	dm := aliLID + "@lid"
	tk := openProposalTask(t, st, dm)
	// The ask is in the DM, so its time is known.
	storeMsg(t, st, db.Message{ID: "REQ", ChatJID: dm, Sender: meJID, IsFromMe: true,
		Content: "بعدلهم وبرسلك النسخة المعدلة", Timestamp: time.Now().Unix() - 86400})

	withAli, without := "newai@g.us", "other@g.us"
	for _, p := range []db.GroupParticipant{
		{GroupJID: withAli, JID: myLID + "@lid", LID: myLID},
		{GroupJID: withAli, JID: aliLID + "@lid", Phone: "966500000003", LID: aliLID},
		{GroupJID: without, JID: meJID, Phone: "966500000009", LID: myLID},
		{GroupJID: without, JID: saraJID, Phone: "966500000001"},
	} {
		pp := p
		if err := st.StoreGroupParticipant(&pp); err != nil {
			t.Fatalf("StoreGroupParticipant: %v", err)
		}
	}
	has := func(chat string) bool {
		open, _ := extract.RecheckPlan(st, chat)
		for _, o := range open {
			if o.ID == tk.ID {
				return true
			}
		}
		return false
	}
	if !has(withAli) {
		t.Fatal("the group with Ali and me must watch the task")
	}
	if has(without) {
		t.Fatal("a group without Ali must not watch the task")
	}

	// The file is posted in the group. The run reads it and closes the task.
	st.StoreChat(&db.Chat{JID: withAli, Name: "New Ai App"})
	now := time.Now().Unix() - 3600
	storeMsg(t, st, db.Message{ID: "GDOC", ChatJID: withAli, Sender: meJID, IsFromMe: true,
		Content: docText, MediaType: "document", Timestamp: now})
	model := &fakeModel{complete: deliveredFile}
	run(t, st, model, withAli, now-1, false)
	if !sawLine(model, "GDOC") {
		t.Fatal("the file in the group never reached the completion check")
	}
	got, _ := st.GetTask(tk.ID)
	if got.Status != "done" {
		t.Errorf("status = %q, want done", got.Status)
	}
}

// TestFileMustComeAfterTheAskAndFromTheOwner: code checks what the model
// says. A file sent before the task was asked, or sent by someone who does
// not own the task, does not close it.
func TestFileMustComeAfterTheAskAndFromTheOwner(t *testing.T) {
	cases := []struct {
		name   string
		doc    db.Message
		closes bool
	}{
		{"before the ask", db.Message{ID: "DOC", Sender: meJID, IsFromMe: true, Timestamp: -60}, false},
		{"from another person", db.Message{ID: "DOC", Sender: aliDM, Timestamp: 600}, false},
		{"from me after the ask", db.Message{ID: "DOC", Sender: meJID, IsFromMe: true, Timestamp: 600}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := newStore(t)
			seedAli(t, st)
			now := time.Now().Unix() - 86400
			storeMsg(t, st, db.Message{ID: "REQ", ChatJID: aliDM, Sender: meJID, IsFromMe: true,
				Content: "بعدلهم وبرسلك النسخة المعدلة", Timestamp: now})
			doc := c.doc
			doc.ChatJID, doc.Content, doc.MediaType = aliDM, docText, "document"
			doc.Timestamp += now
			storeMsg(t, st, doc)
			tk := openProposalTask(t, st, aliDM)

			model := &fakeModel{complete: deliveredFile}
			run(t, st, model, aliDM, now-3600, false)
			if !sawLine(model, "DOC") {
				t.Fatal("the file never reached the completion check")
			}
			got, _ := st.GetTask(tk.ID)
			if (got.Status == "done") != c.closes {
				t.Errorf("status = %q, want closed = %v", got.Status, c.closes)
			}
		})
	}
}
