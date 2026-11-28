package extract_test

import (
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
)

// The live case (Alaa, 2026-11-28): Alaa asked me for a scope of work (on
// me). A month later I asked him for two contracts for it (asked by me). The
// model gave the open theme's id, and the old direction rule made a second
// theme with the same title.
const scopeTitle = "سكوب أوف ورك الاستشارات لعقد Balance"

func seedScopeTheme(t *testing.T, st *db.Store, chat string) *db.Task {
	t.Helper()
	seedPeople(t, st, chat)
	open, err := st.CreateTask(&db.Task{
		Title: scopeTitle, OriginChatJID: chat, AssigneeJID: meJID, CreatorJID: saraJID,
		Kind: extract.DirOnMe, Description: "- السكوب أوف ورك مطلوب للعقود",
		ReviewStatus: db.ReviewPending,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	storeMsg(t, st, db.Message{
		ID: "ASKCONTRACTS", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:   "ابعتلي عقدي الشركتين قبل الخميس عشان يكونوا المرجع للسكوب أوف ورك",
		Timestamp: time.Now().Unix() - 60,
	})
	return open
}

func TestAttachedItemWithOtherDirectionStaysInTheme(t *testing.T) {
	st := newStore(t)
	chat := saraJID // a one-to-one chat with Sara
	open := seedScopeTheme(t, st, chat)

	th := theme(scopeTitle, extract.DirAskedByMe,
		item("ASKCONTRACTS", "ابعتلي عقدي الشركتين قبل الخميس عشان يكونوا المرجع للسكوب أوف ورك"))
	th.ThemeID = open.ID
	res := run(t, st, &fakeModel{themes: []extract.ProposedTheme{th}}, chat, 0, false)

	if res.NewThemes != 0 || res.Attached != 1 {
		t.Fatalf("want the item in theme %d, got new=%d attached=%d (%v) %+v",
			open.ID, res.NewThemes, res.Attached, res.Rejections, res)
	}
	got, _ := st.GetTask(open.ID)
	if len(extract.ItemLines(got.Description)) != 2 {
		t.Errorf("theme should hold 2 items, got %q", got.Description)
	}
	if got.Kind != extract.DirOnMe || got.AssigneeJID != meJID {
		t.Errorf("the theme keeps its kind and assignee, got kind=%q assignee=%q", got.Kind, got.AssigneeJID)
	}
}

func TestSameTitleNewThemeAttachesInstead(t *testing.T) {
	st := newStore(t)
	chat := saraJID
	open := seedScopeTheme(t, st, chat)

	// No theme_id, other direction, and the title written a little
	// differently: case, spaces, hamza form.
	th := theme("سكوب اوف ورك   الاستشارات لعقد balance", extract.DirAskedByMe,
		item("ASKCONTRACTS", "ابعتلي عقدي الشركتين قبل الخميس عشان يكونوا المرجع للسكوب أوف ورك"))
	res := run(t, st, &fakeModel{themes: []extract.ProposedTheme{th}}, chat, 0, false)

	if res.NewThemes != 0 || res.Attached != 1 {
		t.Fatalf("want the item in theme %d, got new=%d attached=%d (%v) %+v",
			open.ID, res.NewThemes, res.Attached, res.Rejections, res)
	}
	var n int
	st.DB.QueryRow(`SELECT COUNT(*) FROM tasks WHERE origin_chat_jid = ?`, chat).Scan(&n)
	if n != 1 {
		t.Errorf("want one theme in the chat, got %d", n)
	}
}

func TestTitleKey(t *testing.T) {
	cases := [][2]string{
		{"سكوب أوف ورك الاستشارات لعقد Balance", "سكوب اوف ورك  استشارات لعقد balance"},
		{"إعداد الفاتورة.", "اعداد فاتوره"},
		{"مستشفى", "مستشفي"},
	}
	for _, c := range cases {
		if extract.TitleKey(c[0]) != extract.TitleKey(c[1]) {
			t.Errorf("%q and %q should have the same key: %q vs %q",
				c[0], c[1], extract.TitleKey(c[0]), extract.TitleKey(c[1]))
		}
	}
	if extract.TitleKey("عقد الصيانة") == extract.TitleKey("عقد التوريد") {
		t.Errorf("two different titles got the same key")
	}
}

// In a one-to-one chat a new theme the model gave in two directions stays
// one theme; the model's direction (the first part) sets the kind. 13 of the
// 14 live duplicate pairs were made this way.
func TestMixedThemeInDirectChatStaysOne(t *testing.T) {
	st := newStore(t)
	chat := saraJID
	seedPeople(t, st, chat)
	now := time.Now().Unix() - 600
	storeMsg(t, st, db.Message{
		ID: "ASK", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content: "ابعتيلي أرقام الميزانية للربع القادم قبل الخميس", Timestamp: now,
	})
	storeMsg(t, st, db.Message{
		ID: "TOME", ChatJID: chat, Sender: saraJID,
		Content: "راجع خطة الميزانية قبل الخميس لو سمحت", Timestamp: now + 60,
	})
	model := &fakeModel{themes: []extract.ProposedTheme{
		theme("الميزانية", extract.DirAskedByMe,
			item("ASK", "ابعتيلي أرقام الميزانية للربع القادم قبل الخميس"),
			item("TOME", "راجع خطة الميزانية قبل الخميس لو سمحت")),
	}}
	res := run(t, st, model, chat, 0, false)
	if len(res.Tasks) != 1 || res.Attached != 1 {
		t.Fatalf("want one theme with both items, got tasks=%d attached=%d (%v)",
			len(res.Tasks), res.Attached, res.Rejections)
	}
	got, _ := st.GetTask(res.Tasks[0].ID)
	if len(extract.ItemLines(got.Description)) != 2 {
		t.Errorf("theme should hold 2 items, got %q", got.Description)
	}
	if got.Kind != extract.DirAskedByMe || got.AssigneeJID != saraJID {
		t.Errorf("the model's direction sets the kind, got kind=%q assignee=%q", got.Kind, got.AssigneeJID)
	}
}

// In a group the model's theme_id is not enough: my request to Sami must not
// land in my own on_me theme. It makes a new theme for Sami.
func TestGroupThemeIDNeedsSameOwner(t *testing.T) {
	st := newStore(t)
	chat := "team@g.us"
	seedPeople(t, st, chat)
	mine, err := st.CreateTask(&db.Task{
		Title: "عقد الصيانة", OriginChatJID: chat, AssigneeJID: meJID, CreatorJID: saraJID,
		Kind: extract.DirOnMe, Description: "- mine", ReviewStatus: db.ReviewPending,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	storeMsg(t, st, db.Message{
		ID: "SAMI", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:  "@966500000002 جهز عقد الصيانة قبل الخميس",
		Mentions: `["966500000002@s.whatsapp.net"]`, Timestamp: time.Now().Unix() - 60,
	})
	th := theme("عقد الصيانة", extract.DirAskedByMe, item("SAMI", "جهز عقد الصيانة قبل الخميس"))
	th.ThemeID = mine.ID
	res := run(t, st, &fakeModel{themes: []extract.ProposedTheme{th}}, chat, 0, false)
	if res.NewThemes != 1 || res.Attached != 0 {
		t.Fatalf("want a new theme for Sami, got new=%d attached=%d (%v)",
			res.NewThemes, res.Attached, res.Rejections)
	}
	if res.Tasks[0].AssigneeJID != samiJID {
		t.Errorf("assignee = %q, want Sami", res.Tasks[0].AssigneeJID)
	}
	got, _ := st.GetTask(mine.ID)
	if got.Description != "- mine" {
		t.Errorf("my theme got items: %q", got.Description)
	}
}
