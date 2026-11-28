package extract_test

import (
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/extract"
)

// seedScopeThemeAt makes the open scope theme with its origin message at
// time at (CreateTask links the origin).
func seedScopeThemeAt(t *testing.T, st *db.Store, chat string, at int64) *db.Task {
	t.Helper()
	seedPeople(t, st, chat)
	storeMsg(t, st, db.Message{
		ID: "ASKSCOPE", ChatJID: chat, Sender: saraJID,
		Content: "محتاجين منك السكوب أوف ورك للاستشارات عشان العقود", Timestamp: at,
	})
	open, err := st.CreateTask(&db.Task{
		Title: scopeTitle, OriginChatJID: chat, OriginMessageID: "ASKSCOPE",
		AssigneeJID: meJID, CreatorJID: saraJID, Kind: extract.DirOnMe,
		Description: "- السكوب أوف ورك مطلوب للعقود", ReviewStatus: db.ReviewPending,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	return open
}

func runScopeAgain(t *testing.T, st *db.Store, chat string, at int64) extract.Result {
	t.Helper()
	storeMsg(t, st, db.Message{
		ID: "ASKREF", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:   "ابعتلي عقدي الشركتين قبل الخميس عشان يكونوا المرجع للسكوب أوف ورك",
		Timestamp: at,
	})
	th := theme(scopeTitle, extract.DirAskedByMe,
		item("ASKREF", "ابعتلي عقدي الشركتين قبل الخميس عشان يكونوا المرجع للسكوب أوف ورك"))
	return run(t, st, &fakeModel{themes: []extract.ProposedTheme{th}}, chat, 0, false)
}

// The live case with Alaa: the same title 26 days later was other work.
func TestSameTitleFarApartMakesTwoThemes(t *testing.T) {
	st := newStore(t)
	chat := saraJID
	now := time.Now().Unix() - 600
	open := seedScopeThemeAt(t, st, chat, now-26*24*3600)

	res := runScopeAgain(t, st, chat, now)
	if res.NewThemes != 1 || res.Attached != 0 {
		t.Fatalf("want a second theme, got new=%d attached=%d (%v)",
			res.NewThemes, res.Attached, res.Rejections)
	}
	got, _ := st.GetTask(open.ID)
	if len(extract.ItemLines(got.Description)) != 1 {
		t.Errorf("the old theme got items: %q", got.Description)
	}
}

func TestSameTitleCloseInTimeJoins(t *testing.T) {
	st := newStore(t)
	chat := saraJID
	now := time.Now().Unix() - 600
	open := seedScopeThemeAt(t, st, chat, now-3*24*3600)

	res := runScopeAgain(t, st, chat, now)
	if res.NewThemes != 0 || res.Attached != 1 {
		t.Fatalf("want the item in theme %d, got new=%d attached=%d (%v)",
			open.ID, res.NewThemes, res.Attached, res.Rejections)
	}
	got, _ := st.GetTask(open.ID)
	if len(extract.ItemLines(got.Description)) != 2 {
		t.Errorf("theme should hold 2 items, got %q", got.Description)
	}
}

// The model's own theme_id still attaches, however far apart.
func TestThemeIDAttachesFarApart(t *testing.T) {
	st := newStore(t)
	chat := saraJID
	now := time.Now().Unix() - 600
	open := seedScopeThemeAt(t, st, chat, now-26*24*3600)
	storeMsg(t, st, db.Message{
		ID: "ASKREF", ChatJID: chat, Sender: meJID, IsFromMe: true,
		Content:   "ابعتلي عقدي الشركتين قبل الخميس عشان يكونوا المرجع للسكوب أوف ورك",
		Timestamp: now,
	})
	th := theme(scopeTitle, extract.DirAskedByMe,
		item("ASKREF", "ابعتلي عقدي الشركتين قبل الخميس عشان يكونوا المرجع للسكوب أوف ورك"))
	th.ThemeID = open.ID
	res := run(t, st, &fakeModel{themes: []extract.ProposedTheme{th}}, chat, 0, false)
	if res.NewThemes != 0 || res.Attached != 1 {
		t.Fatalf("want the item in theme %d, got new=%d attached=%d (%v)",
			open.ID, res.NewThemes, res.Attached, res.Rejections)
	}
}

func TestWithinTitleWindow(t *testing.T) {
	day := int64(24 * 3600)
	if !extract.WithinTitleWindow(100*day, 86*day) || extract.WithinTitleWindow(100*day, 85*day-1) {
		t.Errorf("14 days is the edge")
	}
	if !extract.WithinTitleWindow(0, 5) || !extract.WithinTitleWindow(5, 0) {
		t.Errorf("an unknown time must not block")
	}
}
