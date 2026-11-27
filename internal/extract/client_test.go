package extract_test

import (
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
)

// In these tests Sara is the client and Sami is on my team.

// seedClientChat stores one message from the client, Sara, in a group.
func seedClientChat(t *testing.T, st *db.Store, chat string, m db.Message) {
	t.Helper()
	seedPeople(t, st, chat)
	m.ChatJID = chat
	m.Sender = saraJID
	m.IsGroup = true
	if m.Timestamp == 0 {
		m.Timestamp = time.Now().Unix() - 3600
	}
	storeMsg(t, st, m)
}

// TestTeamClientOnlyInAClientChat — a client's request to the team is kept as
// team_client in a client chat, and dropped in any other chat.
func TestTeamClientOnlyInAClientChat(t *testing.T) {
	quote := "التقرير يطلع فاضي، صلحوه قبل الخميس"
	msg := db.Message{ID: "CL1", Content: "@966500000002 " + quote,
		Mentions: `["966500000002@s.whatsapp.net"]`}
	th := theme("تقرير فاضي", extract.DirTeamClient, item("CL1", quote))

	// A client chat: kept, owned by the team member she mentioned.
	st := newStore(t)
	chat := "client@g.us"
	seedClientChat(t, st, chat, msg)
	if err := st.SetClientChat(chat, true); err != nil {
		t.Fatal(err)
	}
	model := &fakeModel{themes: []extract.ProposedTheme{th}}
	res := run(t, st, model, chat, 0, false)
	if res.Verified != 1 || len(res.Tasks) != 1 {
		t.Fatalf("client chat: want one theme, got verified=%d rejections=%v",
			res.Verified, res.Rejections)
	}
	if len(model.inputs) == 0 || !model.inputs[0].IsClientChat {
		t.Errorf("the model must be told this is a client chat")
	}
	task := res.Tasks[0]
	if task.AssigneeJID != samiJID {
		t.Errorf("owner = %q, want the team member mentioned (Sami)", task.AssigneeJID)
	}
	if task.CreatorJID != saraJID {
		t.Errorf("creator = %q, want the client (Sara)", task.CreatorJID)
	}
	for _, o := range res.Outcomes {
		if o.Kept && o.Direction != extract.DirTeamClient {
			t.Errorf("direction = %q, want team_client", o.Direction)
		}
	}

	// The same message in a chat that is not a client chat: dropped.
	st2 := newStore(t)
	other := "team@g.us"
	seedClientChat(t, st2, other, msg)
	model2 := &fakeModel{themes: []extract.ProposedTheme{th}}
	res2 := run(t, st2, model2, other, 0, false)
	if res2.Verified != 0 || len(res2.Tasks) != 0 {
		t.Fatalf("non-client chat: a client's request must be dropped, got %d", res2.Verified)
	}
	if res2.Rejections[extract.RejectNotMine] == 0 {
		t.Errorf("want a not-mine rejection, got %v", res2.Rejections)
	}
	if model2.inputs[0].IsClientChat {
		t.Errorf("a normal chat must not be sent as a client chat")
	}
}

// TestTeamClientNoMentionHasNoOwner — a client's request with no name in it
// has no owner, never the client herself.
func TestTeamClientNoMentionHasNoOwner(t *testing.T) {
	st := newStore(t)
	chat := "client@g.us"
	quote := "الخريطة لازم تتغير قبل الخميس"
	seedClientChat(t, st, chat, db.Message{ID: "CL2", Content: quote})
	st.SetClientChat(chat, true)
	th := theme("تغيير الخريطة", extract.DirTeamClient, item("CL2", quote))
	th.OwnerText = "Sara Haddad"
	res := run(t, st, &fakeModel{themes: []extract.ProposedTheme{th}}, chat, 0, false)
	if len(res.Tasks) != 1 {
		t.Fatalf("want one theme, got %v", res.Rejections)
	}
	if res.Tasks[0].AssigneeJID != "" {
		t.Errorf("owner = %q, want none", res.Tasks[0].AssigneeJID)
	}
}

// TestClientMentioningMeStaysOnMe — in a client chat, a client who mentions
// me asks ME: the theme is on me, whatever the model says.
func TestClientMentioningMeStaysOnMe(t *testing.T) {
	st := newStore(t)
	chat := "client@g.us"
	quote := "ارسل لنا العرض قبل الخميس"
	seedClientChat(t, st, chat, db.Message{ID: "CL3", Content: "@966500000009 " + quote,
		Mentions: `["966500000009@s.whatsapp.net"]`})
	st.SetClientChat(chat, true)
	th := theme("العرض", extract.DirTeamClient, item("CL3", quote))
	res := run(t, st, &fakeModel{themes: []extract.ProposedTheme{th}}, chat, 0, false)
	if len(res.Tasks) != 1 {
		t.Fatalf("want one theme, got %v", res.Rejections)
	}
	if res.Tasks[0].AssigneeJID != meJID {
		t.Errorf("owner = %q, want me", res.Tasks[0].AssigneeJID)
	}
	for _, o := range res.Outcomes {
		if o.Kept && o.Direction != extract.DirOnMe {
			t.Errorf("direction = %q, want on_me", o.Direction)
		}
	}
}

// TestDirectionTeamClient checks the rule itself.
func TestDirectionTeamClient(t *testing.T) {
	st := newStore(t)
	seedPeople(t, st, "client@g.us")
	me := extract.LoadSelf(st)

	ask := extract.Line{SenderJID: saraJID, Text: "التقرير يطلع فاضي"}
	if got := extract.DirectionIn(ask, nil, me, true, true, extract.DirTeamClient, nil); got != extract.DirTeamClient {
		t.Errorf("client request in a client chat: got %q", got)
	}
	if got := extract.DirectionIn(ask, nil, me, true, false, extract.DirTeamClient, nil); got != "" {
		t.Errorf("client request in a normal chat: got %q", got)
	}
	if got := extract.DirectionIn(ask, nil, me, true, true, extract.DirOnMe, nil); got != "" {
		t.Errorf("without the model's team_client it is not kept: got %q", got)
	}
	promise := extract.Line{SenderJID: saraJID, Text: "انا هعملها بكرة"}
	if got := extract.DirectionIn(promise, nil, me, true, true, extract.DirTeamClient, nil); got != "" {
		t.Errorf("somebody's own promise is not team work: got %q", got)
	}
	mine := extract.Line{FromMe: true, Text: "@Sami جهز التقرير", Mentions: []string{samiJID}}
	if got := extract.DirectionIn(mine, nil, me, true, true, extract.DirTeamClient, nil); got != extract.DirAskedByMe {
		t.Errorf("my own request stays asked_by_me: got %q", got)
	}
}

// TestOpenThemeKindNeedsClientChat — an open theme somebody else asked, not
// on me, reads as team_client only in a client chat. Elsewhere it reads as
// before (asked_by_me).
func TestOpenThemeKindNeedsClientChat(t *testing.T) {
	for _, client := range []bool{false, true} {
		st := newStore(t)
		chat := "client@g.us"
		seedClientChat(t, st, chat, db.Message{ID: "CL4", Content: "التقرير يطلع فاضي قبل الخميس"})
		st.SetClientChat(chat, client)
		if _, err := st.CreateTask(&db.Task{Title: "تقرير", AssigneeJID: samiJID,
			CreatorJID: saraJID, OriginChatJID: chat}); err != nil {
			t.Fatal(err)
		}
		model := &fakeModel{}
		run(t, st, model, chat, 0, true)
		if len(model.inputs) == 0 || len(model.inputs[0].OpenThemes) != 1 {
			t.Fatalf("client=%v: the open theme was not given", client)
		}
		want := extract.DirAskedByMe
		if client {
			want = extract.DirTeamClient
		}
		if got := model.inputs[0].OpenThemes[0].Direction; got != want {
			t.Errorf("client=%v: direction = %q, want %q", client, got, want)
		}
	}
}
