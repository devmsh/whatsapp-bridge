package extract_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
)

// The real case (task 399, 5 Oct 2026): Ali asks me for my consulting scope
// of work, for his contracts. I say I do not know how to write it. Days
// later Ali writes it himself and sends two screenshots of the contract.
// Nobody writes "done": the screenshots of the finished work are the news.
// The task is on me, and the person who asked sent the proof.

const scopeTask = "سكوب أوف ورك الاستشارات لعقد Balance"

// openScopeTask is task 399: on me, asked by Ali in the DM.
func openScopeTask(t *testing.T, st *db.Store) *db.Task {
	t.Helper()
	tk, err := st.CreateTask(&db.Task{
		Title: scopeTask, OriginChatJID: aliDM, OriginMessageID: "ASK",
		AssigneeJID: meJID, CreatorJID: aliDM, ReviewStatus: db.ReviewAccepted,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	return tk
}

// describe stores an image description, like the Haiku describer does.
func describe(t *testing.T, st *db.Store, chat, id, text string) {
	t.Helper()
	if _, err := st.DB.Exec(`INSERT INTO media_understanding
		(chat_jid, message_id, kind, content, status) VALUES (?, ?, 'description', ?, 'ok')`,
		chat, id, text); err != nil {
		t.Fatalf("describe: %v", err)
	}
}

// screenshotDone answers like a model that counts a screenshot of the
// finished contract: it closes the scope task on the first image line.
func screenshotDone(in extract.CompletionInput) []extract.ProposedCompletion {
	for _, l := range in.Chunk.Lines {
		if l.MediaType != "image" || l.Context || !strings.Contains(l.Text, "[image]") {
			continue
		}
		for _, o := range in.Open {
			if o.Title == scopeTask {
				return []extract.ProposedCompletion{{TaskID: o.ID, EvidenceID: "#" + l.MessageID,
					Evidence: l.Text, Confidence: 0.9}}
			}
		}
	}
	return nil
}

// seedScopeDM writes the ask, my "I do not know", and the image (from
// sender) days later. Each is on its own day, so each is its own chunk.
func seedScopeDM(t *testing.T, st *db.Store, sender string) {
	t.Helper()
	day := int64(86400)
	now := time.Now().Unix() - 10*day
	fromMe := sender == meJID
	for _, m := range []db.Message{
		{ID: "ASK", Sender: aliDM, Content: "ابعتلي سكوب الشغل تبع الاستشارات عشان اكتب العقود", Timestamp: now},
		{ID: "IDK", Sender: meJID, IsFromMe: true, Content: "والله مش عارف كيف اكتبه", Timestamp: now + 2*day},
		{ID: "IMG", Sender: sender, IsFromMe: fromMe, Content: "[image:store/images/IMG.jpg]",
			MediaType: "image", Timestamp: now + 6*day},
		{ID: "SAY", Sender: sender, IsFromMe: fromMe, Content: "بس قعدت اخلص عقدك", Timestamp: now + 6*day + 300},
		{ID: "HI", Sender: aliDM, Content: "صباح الخير", Timestamp: now + 6*day + 4000},
	} {
		m.ChatJID = aliDM
		storeMsg(t, st, m)
	}
	describe(t, st, aliDM, "IMG", "Screenshot of a consulting agreement, scope of work: Month 1 — Onboard & discover")
}

// TestScreenshotFromTheRequesterClosesTheTask: the image line, with its
// description, reaches the model in a recheck and in a normal run, and
// the person who asked is a person of the task, so it can close it.
func TestScreenshotFromTheRequesterClosesTheTask(t *testing.T) {
	t.Run("recheck", func(t *testing.T) {
		st := newStore(t)
		seedAli(t, st)
		seedScopeDM(t, st, aliDM)
		tk := openScopeTask(t, st)
		model := &fakeModel{complete: screenshotDone}
		d := extract.Deps{Store: st, Extractor: model, Loc: riyadh(t)}
		res, err := extract.RecheckCompletions(context.Background(), d, aliDM, 0)
		if err != nil {
			t.Fatalf("RecheckCompletions: %v", err)
		}
		if !sawLine(model, "IMG") {
			t.Fatal("the screenshot never reached the model")
		}
		for _, in := range model.checked {
			for _, l := range in.Chunk.Lines {
				if l.MessageID == "IMG" && !strings.Contains(l.Text, "[image] Screenshot of a consulting") {
					t.Errorf("the image line lost its description: %q", l.Text)
				}
			}
			for _, o := range in.Open {
				if o.ID == tk.ID && (o.CreatorJID != aliDM || o.CreatorIsMe) {
					t.Errorf("the open task must carry who asked: %+v", o)
				}
			}
		}
		if sawLine(model, "HI") {
			t.Error("small talk was sent to the model")
		}
		if len(res.Completions) != 1 {
			t.Fatalf("want one completion, got %+v", res.Completions)
		}
		if got, _ := st.GetTask(tk.ID); got.Status != "done" {
			t.Errorf("status = %q, want done", got.Status)
		}
	})
	t.Run("run", func(t *testing.T) {
		st := newStore(t)
		seedAli(t, st)
		seedScopeDM(t, st, aliDM)
		tk := openScopeTask(t, st)
		model := &fakeModel{complete: screenshotDone}
		run(t, st, model, aliDM, time.Now().Unix()-5*86400, false)
		if !sawLine(model, "IMG") {
			t.Fatal("the screenshot never reached the completion check")
		}
		if got, _ := st.GetTask(tk.ID); got.Status != "done" {
			t.Errorf("status = %q, want done", got.Status)
		}
	})
}

// TestThirdPersonImageOrFileCannotClose: a screenshot or a file from
// someone who neither owns nor asked for the task never closes it, even
// when the model says so.
func TestThirdPersonImageOrFileCannotClose(t *testing.T) {
	for _, media := range []string{"image", "document"} {
		t.Run(media, func(t *testing.T) {
			st := newStore(t)
			seedAli(t, st)
			group := "team@g.us"
			st.StoreChat(&db.Chat{JID: group, Name: "Team"})
			now := time.Now().Unix() - 86400
			storeMsg(t, st, db.Message{ID: "ASK", ChatJID: group, Sender: aliDM,
				Content: "ابعتلي سكوب الشغل تبع الاستشارات", Timestamp: now})
			content := "[image:store/images/X.jpg]"
			if media == "document" {
				content = "[document:Balance-Scope.pdf]"
			}
			storeMsg(t, st, db.Message{ID: "IMG", ChatJID: group, Sender: saraJID, Content: content,
				MediaType: media, Timestamp: now + 600})
			describe(t, st, group, "IMG", "Screenshot of a consulting agreement, scope of work")
			tk, err := st.CreateTask(&db.Task{
				Title: scopeTask, OriginChatJID: group, OriginMessageID: "ASK",
				AssigneeJID: meJID, CreatorJID: aliDM, ReviewStatus: db.ReviewAccepted,
			})
			if err != nil {
				t.Fatalf("CreateTask: %v", err)
			}
			model := &fakeModel{complete: func(in extract.CompletionInput) []extract.ProposedCompletion {
				for _, l := range in.Chunk.Lines {
					if l.MessageID == "IMG" && !l.Context {
						return []extract.ProposedCompletion{{TaskID: tk.ID, EvidenceID: "#IMG",
							Evidence: l.Text, Confidence: 0.95}}
					}
				}
				return nil
			}}
			run(t, st, model, group, now-3600, false)
			d := extract.Deps{Store: st, Extractor: model, Loc: riyadh(t)}
			if _, err := extract.RecheckCompletions(context.Background(), d, group, 0); err != nil {
				t.Fatalf("RecheckCompletions: %v", err)
			}
			if got, _ := st.GetTask(tk.ID); got.Status == "done" {
				t.Errorf("a %s from a third person closed the task", media)
			}
		})
	}
}

// TestRecheckCapAsksDeliveriesFirst: when the cost cap cannot ask about
// every chunk, the chunk with the screenshot is asked before the chunks
// that only hold the task's own messages.
func TestRecheckCapAsksDeliveriesFirst(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	seedScopeDM(t, st, aliDM)
	// Many replies to the ask, before the image: they fill the first chunks.
	base := time.Now().Unix() - 9*86400
	for i := 0; i < 40; i++ {
		storeMsg(t, st, db.Message{ID: fmt.Sprintf("R%02d", i), ChatJID: aliDM, Sender: aliDM,
			Content: fmt.Sprintf("سؤال رقم %d عن السكوب", i), ReplyToID: "ASK",
			Timestamp: base + int64(i)*60})
	}
	tk := openScopeTask(t, st)
	model := &fakeModel{complete: screenshotDone}
	d := extract.Deps{Store: st, Extractor: model, Loc: riyadh(t)}
	res, err := extract.RecheckCompletions(context.Background(), d, aliDM, 1)
	if err != nil {
		t.Fatalf("RecheckCompletions: %v", err)
	}
	if res.Chunks < 2 || res.Asked != 1 {
		t.Fatalf("want 2+ chunks and 1 asked, got %d chunks, %d asked", res.Chunks, res.Asked)
	}
	if got, _ := st.GetTask(tk.ID); got.Status != "done" {
		t.Errorf("with a cap of 1 the screenshot chunk must be asked first; status = %q", got.Status)
	}
}

// alwaysClose is a model that says the IMG line finishes task id.
func alwaysClose(id *int64) *fakeModel {
	return &fakeModel{complete: func(in extract.CompletionInput) []extract.ProposedCompletion {
		for _, l := range in.Chunk.Lines {
			if l.MessageID == "IMG" && !l.Context {
				return []extract.ProposedCompletion{{TaskID: *id, EvidenceID: "#IMG",
					Evidence: l.Text, Confidence: 0.95}}
			}
		}
		return nil
	}}
}

// TestRequesterProofNeedsARealGap: code, not only the model, refuses an
// image from the person who asked when it may be the material to start the
// work, and any image when nothing says it came after the ask.
func TestRequesterProofNeedsARealGap(t *testing.T) {
	const lidOfAli = aliLID + "@lid"
	cases := []struct {
		name   string
		imgAt  int64  // seconds after the ask
		sender string // who sends the image
		owner  string // the task's assignee
		noAsk  bool   // the ask message is not stored
		closes bool
	}{
		{"image before the ask", -600, aliDM, meJID, false, false},
		{"template right after the ask", 300, aliDM, meJID, false, false},
		{"two hours after, same talk", 7200, aliDM, meJID, false, false},
		{"days after", 3 * 86400, aliDM, meJID, false, true},
		{"days after, sender in LID form", 3 * 86400, lidOfAli, meJID, false, true},
		{"no ask time known", 3 * 86400, aliDM, meJID, true, false},
		{"no owner, a third person", 3 * 86400, saraJID, "", false, false},
		{"no owner, the requester", 3 * 86400, aliDM, "", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := newStore(t)
			seedAli(t, st)
			group := "team@g.us"
			st.StoreChat(&db.Chat{JID: group, Name: "Team"})
			ask := time.Now().Unix() - 5*86400
			if !c.noAsk {
				storeMsg(t, st, db.Message{ID: "ASK", ChatJID: group, Sender: aliDM,
					Content: "ابعتلي سكوب الشغل تبع الاستشارات عشان العقود", Timestamp: ask})
			}
			storeMsg(t, st, db.Message{ID: "IMG", ChatJID: group, Sender: c.sender,
				Content: "[image:store/images/IMG.jpg]", MediaType: "image", Timestamp: ask + c.imgAt})
			storeMsg(t, st, db.Message{ID: "SAY", ChatJID: group, Sender: c.sender,
				Content: "هاد السكوب كامل زي ما طلبت", Timestamp: ask + c.imgAt + 60})
			describe(t, st, group, "IMG", "Screenshot of a consulting scope of work")
			tk, err := st.CreateTask(&db.Task{
				Title: scopeTask, OriginChatJID: group, OriginMessageID: "ASK",
				AssigneeJID: c.owner, CreatorJID: aliDM, ReviewStatus: db.ReviewAccepted,
			})
			if err != nil {
				t.Fatalf("CreateTask: %v", err)
			}
			id := tk.ID
			model := alwaysClose(&id)
			d := extract.Deps{Store: st, Extractor: model, Loc: riyadh(t)}
			if _, err := extract.RecheckCompletions(context.Background(), d, group, 0); err != nil {
				t.Fatalf("RecheckCompletions: %v", err)
			}
			if got, _ := st.GetTask(tk.ID); (got.Status == "done") != c.closes {
				t.Errorf("status = %q, want closed = %v", got.Status, c.closes)
			}
		})
	}
}

// TestOtherTasksRequesterCannotCloseThisTask: in a group, Sara asked for
// task B and Ali asked for task A. Sara's image is proof for B at most,
// never for A, even when the model proposes A.
func TestOtherTasksRequesterCannotCloseThisTask(t *testing.T) {
	st := newStore(t)
	seedAli(t, st)
	group := "team@g.us"
	st.StoreChat(&db.Chat{JID: group, Name: "Team"})
	ask := time.Now().Unix() - 5*86400
	storeMsg(t, st, db.Message{ID: "ASKA", ChatJID: group, Sender: aliDM, Content: "ابعتلي سكوب الشغل", Timestamp: ask})
	storeMsg(t, st, db.Message{ID: "ASKB", ChatJID: group, Sender: saraJID, Content: "جهزلي تصميم البوستر", Timestamp: ask + 60})
	storeMsg(t, st, db.Message{ID: "IMG", ChatJID: group, Sender: saraJID,
		Content: "[image:store/images/IMG.jpg]", MediaType: "image", Timestamp: ask + 3*86400})
	describe(t, st, group, "IMG", "Screenshot of a consulting scope of work")
	a, _ := st.CreateTask(&db.Task{Title: scopeTask, OriginChatJID: group, OriginMessageID: "ASKA",
		AssigneeJID: meJID, CreatorJID: aliDM, ReviewStatus: db.ReviewAccepted})
	b, _ := st.CreateTask(&db.Task{Title: "تصميم البوستر", OriginChatJID: group, OriginMessageID: "ASKB",
		AssigneeJID: meJID, CreatorJID: saraJID, ReviewStatus: db.ReviewAccepted})
	id := a.ID
	d := extract.Deps{Store: st, Extractor: alwaysClose(&id), Loc: riyadh(t)}
	if _, err := extract.RecheckCompletions(context.Background(), d, group, 0); err != nil {
		t.Fatalf("RecheckCompletions: %v", err)
	}
	if got, _ := st.GetTask(a.ID); got.Status == "done" {
		t.Error("Sara's image closed Ali's task")
	}
	if got, _ := st.GetTask(b.ID); got.Status == "done" {
		t.Error("task B was never proposed, it must stay open")
	}
}

// TestBareImageInAQuietChunkCostsNoCall: in a live run, a chunk with no
// work in it and an image followed only by "تمام" asks no completion call;
// the same image with real words after it does.
func TestBareImageInAQuietChunkCostsNoCall(t *testing.T) {
	for _, c := range []struct {
		after string
		asks  bool
	}{{"تمام", false}, {"بس قعدت اخلص عقدك", true}} {
		t.Run(c.after, func(t *testing.T) {
			st := newStore(t)
			seedAli(t, st)
			now := time.Now().Unix() - 10*86400
			storeMsg(t, st, db.Message{ID: "ASK", ChatJID: aliDM, Sender: aliDM, Content: "ابعتلي السكوب", Timestamp: now})
			openScopeTask(t, st)
			img := now + 5*86400
			storeMsg(t, st, db.Message{ID: "IMG", ChatJID: aliDM, Sender: aliDM,
				Content: "[image:store/images/IMG.jpg]", MediaType: "image", Timestamp: img})
			storeMsg(t, st, db.Message{ID: "SAY", ChatJID: aliDM, Sender: aliDM, Content: c.after, Timestamp: img + 60})
			describe(t, st, aliDM, "IMG", "Screenshot of a consulting scope of work")
			model := &fakeModel{}
			run(t, st, model, aliDM, img-1, false)
			if got := len(model.checked) > 0; got != c.asks {
				t.Errorf("completion asked = %v, want %v", got, c.asks)
			}
		})
	}
}
