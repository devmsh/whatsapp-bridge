package extract_test

import (
	"context"
	"testing"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
)

// The real chat of task 539, 19 Oct 2026, "KSA Real eState". Alaa is the
// person to coordinate WITH; Islam is the one I spoke to, and he said yes.
const (
	islamJID = "972592239213@s.whatsapp.net"
	alaaLID  = "157419191689245@s.whatsapp.net"
	case1    = "لازم تخلصي من RevXai في أقرب ثانية ممكنة بالتنسيق مع @157419191689245"
)

func case1Chunk() (extract.Chunk, extract.Line) {
	islam := line("ISL", 100, "Islam Hany", "انا فل لووود بين ريفاكس حاضر ميمبر بلاس وواتس اب هيرو . فبقدر اساعد فقط")
	islam.SenderJID = islamJID
	req := line("REQ", 166, "Me", case1)
	req.SenderJID, req.FromMe = meJID, true
	req.Mentions = []string{alaaLID}
	req.ReplyTo = "ISL"
	yes := line("YES", 185, "Islam Hany", "ان شاء الله")
	yes.SenderJID, yes.ReplyTo = islamJID, "REQ"
	return chunkWith(islam, req, yes), req
}

// TestPartnerMentionIsNotTheOwner — "بالتنسيق مع @Alaa" makes Alaa a partner.
// The owner is Islam: the request answers him, and he said yes.
func TestPartnerMentionIsNotTheOwner(t *testing.T) {
	if !extract.MentionIsPartner(case1, "@157419191689245") {
		t.Fatal("a mention after \"بالتنسيق مع\" must be a partner")
	}
	if extract.MentionIsPartner("@157419191689245 جهز العقد", "@157419191689245") {
		t.Error("a mention at the start is the doer, not a partner")
	}
	c, req := case1Chunk()
	v, _, ok := extract.Verify(c, proposal("#REQ", req.Text, "إنهاء شغل RevXai"))
	if !ok {
		t.Fatal("the proposal should verify")
	}
	v.Task.OwnerText = "Alaa Saqer" // what the model said
	roster := []extract.RosterPerson{{JID: alaaLID, Name: "Alaa Saqer"}, {JID: islamJID, Name: "Islam Hany"}}
	jid, src := extract.ResolveOwner(v, roster)
	if jid != islamJID {
		t.Errorf("owner = %q (%s), want Islam", jid, src)
	}

	// No reply target: the yes just after still names the doer.
	req2 := req
	req2.ReplyTo = ""
	yes := c.Lines[2]
	c2 := chunkWith(req2, yes)
	v2, _, _ := extract.Verify(c2, proposal("#REQ", req.Text, "إنهاء شغل RevXai"))
	v2.Task.OwnerText = "Alaa Saqer"
	if jid, src := extract.ResolveOwner(v2, roster); jid != islamJID {
		t.Errorf("owner from the yes = %q (%s), want Islam", jid, src)
	}
}

// TestPlainMentionStaysTheOwner — "@Sara جهز العقد" still makes Sara the owner.
func TestPlainMentionStaysTheOwner(t *testing.T) {
	l := line("M1", 100, "Me", "@966500000001 جهز العقد قبل الخميس")
	l.SenderJID, l.FromMe, l.Mentions = meJID, true, []string{saraJID}
	v, _, ok := extract.Verify(chunkWith(l), proposal("#M1", l.Text, "العقد"))
	if !ok {
		t.Fatal("verify")
	}
	if jid, _ := extract.ResolveOwner(v, nil); jid != saraJID {
		t.Errorf("owner = %q, want Sara", jid)
	}
}

// TestHandedOffAskIsDropped — I asked, and named someone to coordinate with
// the doer: the follow-up is theirs, so no asked_by_me theme. A plain ask
// with a mention is kept, owned by the person mentioned.
func TestHandedOffAskIsDropped(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	now := seedChat(t, st, chat) // REQ: "@Sara جهز العقد قبل الخميس"
	storeMsg(t, st, db.Message{
		ID: "HAND", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:  "@966500000001 لازم تخلصي العرض بالتنسيق مع @966500000002",
		Mentions: `["966500000001@s.whatsapp.net","966500000002@s.whatsapp.net"]`, Timestamp: now + 60,
	})
	model := &fakeModel{themes: []extract.ProposedTheme{
		theme("العقد", extract.DirAskedByMe, item("REQ", "جهز العقد قبل الخميس")),
		theme("العرض", extract.DirAskedByMe, item("HAND", "لازم تخلصي العرض بالتنسيق مع")),
	}}
	res := run(t, st, model, chat, 0, false)
	if res.Rejections[extract.RejectHandedOff] != 1 {
		t.Errorf("handed_off = %d, want 1 (%+v)", res.Rejections[extract.RejectHandedOff], res.Rejections)
	}
	if len(res.Tasks) != 1 {
		t.Fatalf("want 1 task, got %d", len(res.Tasks))
	}
	if res.Tasks[0].AssigneeJID != saraJID {
		t.Errorf("assignee = %q, want Sara", res.Tasks[0].AssigneeJID)
	}

	me := extract.LoadSelf(st)
	onMe := extract.Line{Text: "انا بجهزها بالتنسيق مع @966500000002", FromMe: true, SenderJID: meJID,
		Mentions: []string{samiJID}}
	if extract.Direction(onMe, nil, me, true, extract.DirOnMe, nil) != extract.DirOnMe {
		t.Error("my own promise with a partner must stay on_me")
	}
	withMe := extract.Line{Text: "@966500000001 جهزيه بالتنسيق معي", FromMe: true, SenderJID: meJID,
		Mentions: []string{saraJID}}
	if extract.HandedOff(withMe, me) {
		t.Error("\"بالتنسيق معي\" keeps the follow-up with me")
	}
}

// The real message of task 372, 6 Nov 2026. One clause says "I prepared
// everything and sent it"; the rest says he did not send his part, the
// print failed, and I follow up on Sunday. Not done.
const case3 = "ما شفناه البعثي ما ارسلي عنه ولا شاركني بيانات الحساب، بشوفه معاه بكرة في الاجتماع ان شاء الله\n\nبخصوص عبد العزيز جهزتله كل المطلوب وارسلته، بس عبل ما عرفنا نجيب البرنت كانت بعد ال٤، فان شاء الله بتابع معاه من الأحد من بدري واذا تعطلت بشيء مباشرة ببلغك"

// TestNotYetMessageDoesNotClose — neither the code rule nor the model's
// quote of the happy clause may close a task with this message.
func TestNotYetMessageDoesNotClose(t *testing.T) {
	if !extract.LooksUnfinished(case3) {
		t.Error("the case 3 message must read as unfinished")
	}
	for _, ok := range []string{"تم ✅", "كله pushed و اتاكت", "الحاجة كلها اترفعت خلاص علي الجت هب", "[document:CR.pdf]"} {
		if extract.LooksUnfinished(ok) {
			t.Errorf("%q must not read as unfinished", ok)
		}
	}

	open := []extract.OpenTask{{ID: 372, Title: "تجهيز الورق", OriginMessageID: "REQ"}}
	lines := []extract.Line{{MessageID: "R", Text: case3, ReplyTo: "REQ", FromMe: true}}
	if len(extract.DoneReplies(lines, open)) != 0 {
		t.Error("the code rule closed the task on a not-yet message")
	}

	// The model quotes only the happy clause; the recheck must refuse it.
	st := newStore(t)
	chat := "966500000001@s.whatsapp.net"
	seedPeople(t, st, chat)
	storeMsg(t, st, db.Message{ID: "REQ", ChatJID: chat, Sender: saraJID,
		Content: "سكرت مع عبد العزيز واتفقنا علي الورق الي لازم كل واحد يجهزه", Timestamp: 1000})
	storeMsg(t, st, db.Message{ID: "UPD", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content: case3, Timestamp: 2000})
	tk, err := st.CreateTask(&db.Task{Title: "تجهيز الورق المتفق عليه مع عبد العزيز",
		OriginChatJID: chat, OriginMessageID: "REQ", AssigneeJID: meJID, CreatorJID: saraJID,
		ReviewStatus: db.ReviewAccepted})
	if err != nil {
		t.Fatal(err)
	}
	model := &fakeModel{complete: func(in extract.CompletionInput) []extract.ProposedCompletion {
		return []extract.ProposedCompletion{{TaskID: tk.ID, EvidenceID: "#UPD",
			Evidence: "بخصوص عبد العزيز جهزتله كل المطلوب وارسلته", Confidence: 0.95}}
	}}
	res, err := extract.RecheckCompletions(context.Background(),
		extract.Deps{Store: st, Extractor: model, Loc: riyadh(t)}, chat, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.checked) == 0 {
		t.Fatal("the model was never asked, so the test proves nothing")
	}
	if len(res.Completions) != 0 {
		t.Errorf("closed on a not-yet message: %+v", res.Completions)
	}
	if got, _ := st.GetTask(tk.ID); got.Status == "done" {
		t.Error("task is done")
	}
}
