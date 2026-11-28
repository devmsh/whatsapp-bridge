package db

import (
	"path/filepath"
	"testing"
	"time"
)

const (
	kMe      = "966500000001@s.whatsapp.net"
	kMeLID   = "111111@lid"
	kSami    = "966500000002@s.whatsapp.net"
	kSamiLID = "222222@lid"
	kClient  = "120363000000000001@g.us"
	kTeam    = "120363000000000002@g.us"
)

// kindStore is a store where "me" and Sami are known in both forms, and
// kClient is a client chat.
func kindStore(t *testing.T) *Store {
	t.Helper()
	st, err := NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.PutSyncState(OwnJIDKey, kMe))
	must(st.StoreContact(&Contact{JID: kMe, LID: "111111", Phone: "966500000001", Name: "Me"}))
	must(st.StoreContact(&Contact{JID: kSami, LID: "222222", Phone: "966500000002", PushName: "Sami N"}))
	must(st.StoreChat(&Chat{JID: kTeam, Name: "Team", ChatType: "group"}))
	must(st.SetClientChat(kClient, true))
	return st
}

func rawTask(t *testing.T, st *Store, title, assignee, creator, chat string) int64 {
	t.Helper()
	tk, err := st.CreateTask(&Task{Title: title, AssigneeJID: assignee, CreatorJID: creator,
		OriginChatJID: chat, OriginMessageID: "m-" + title, ReviewStatus: ReviewPending})
	if err != nil {
		t.Fatal(err)
	}
	return tk.ID
}

func kindOf(t *testing.T, st *Store, id int64) string {
	t.Helper()
	tk, err := st.GetTask(id)
	if err != nil || tk == nil {
		t.Fatalf("GetTask %d: %v", id, err)
	}
	return tk.Kind
}

// TestBackfillTaskKinds — old rows get the same kind the extractor gives open
// themes, "me" is matched in its LID form too, and the backfill runs once.
func TestBackfillTaskKinds(t *testing.T) {
	st := kindStore(t)
	onMe := rawTask(t, st, "a", kMe, kSami, kTeam)
	onMeLID := rawTask(t, st, "b", kMeLID, kSami, kClient)
	asked := rawTask(t, st, "c", kSami, kMe, kTeam)
	askedNoOwner := rawTask(t, st, "d", "", kMe, kTeam)
	client := rawTask(t, st, "e", kSami, kSamiLID, kClient)
	clientMine := rawTask(t, st, "f", kSami, kMeLID, kClient)

	// A fresh store already ran the backfill (on no rows). Clear the mark to
	// run it on these rows, as on the first start after the update.
	if _, err := st.DB.Exec(`DELETE FROM sync_state WHERE key = ?`, taskKindBackfillKey); err != nil {
		t.Fatal(err)
	}
	if err := st.backfillTaskKinds(); err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{onMe: KindOnMe, onMeLID: KindOnMe, asked: KindAskedByMe,
		askedNoOwner: KindAskedByMe, client: KindTeamClient, clientMine: KindAskedByMe}
	for id, k := range want {
		if got := kindOf(t, st, id); got != k {
			t.Errorf("task %d: kind %q, want %q", id, got, k)
		}
	}

	// Once: a row cleared after the mark is not touched again.
	st.DB.Exec(`UPDATE tasks SET kind = '' WHERE id = ?`, onMe)
	if err := st.backfillTaskKinds(); err != nil {
		t.Fatal(err)
	}
	if got := kindOf(t, st, onMe); got != "" {
		t.Errorf("backfill ran twice: kind %q", got)
	}
}

// TestBackfillWaitsForOwnJID — without own_jid nothing is marked, so a later
// start still does the work.
func TestBackfillWaitsForOwnJID(t *testing.T) {
	st, err := NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if v, _, _ := st.GetSyncState(taskKindBackfillKey); v != "" {
		t.Fatalf("marked without own_jid: %q", v)
	}
}

// TestListTasksKindAndChat — ?kind and ?chat filters: chat is the origin, or
// a linked message, in either DM form.
func TestListTasksKindAndChat(t *testing.T) {
	st := kindStore(t)
	a := rawTask(t, st, "a", kMe, kSami, kTeam)   // on me, made in Team
	b := rawTask(t, st, "b", kSami, kMe, kSami)   // asked by me, made in Sami's DM (phone)
	c := rawTask(t, st, "c", kSami, kMe, kClient) // linked to Sami's DM (LID form)
	st.LinkTaskMessage(c, kSamiLID, "x1", "evidence")
	for id, k := range map[int64]string{a: KindOnMe, b: KindAskedByMe, c: KindAskedByMe} {
		st.DB.Exec(`UPDATE tasks SET kind = ? WHERE id = ?`, k, id)
	}

	got, err := st.ListTasksFiltered(TaskFilter{Kind: KindOnMe})
	if err != nil || len(got) != 1 || got[0].ID != a {
		t.Fatalf("kind on_me: %v %v", got, err)
	}
	for _, form := range []string{kSami, kSamiLID} {
		got, err = st.ListTasksFiltered(TaskFilter{Chat: form})
		if err != nil || len(got) != 2 {
			t.Fatalf("chat %s: want b and c, got %d (%v)", form, len(got), err)
		}
	}
	got, _ = st.ListTasksFiltered(TaskFilter{Chat: kTeam})
	if len(got) != 1 || got[0].ID != a {
		t.Fatalf("chat Team: %v", got)
	}
	// Names and items are filled.
	if got[0].OwnerName != "Me" || got[0].RequesterName != "Sami N" || got[0].ChatName != "Team" {
		t.Errorf("names: owner %q requester %q chat %q", got[0].OwnerName, got[0].RequesterName, got[0].ChatName)
	}
	if got[0].Items == nil {
		t.Errorf("items must be [] not nil")
	}
}

// TestCountTasks — open per kind, done, not a task, overdue and due soon.
func TestCountTasks(t *testing.T) {
	st := kindStore(t)
	now := time.Now().Unix()
	mk := func(kind, status, review string, due int64, chat string) {
		id := rawTask(t, st, kind+status+review+chat+time.Now().String(), "", "", chat)
		st.DB.Exec(`UPDATE tasks SET kind=?, status=?, review_status=?, due_at=? WHERE id=?`,
			kind, status, review, due, id)
	}
	mk(KindOnMe, TaskOpen, ReviewPending, now-3600, kTeam)
	mk(KindOnMe, TaskInProgress, ReviewAccepted, now+24*3600, kTeam)
	mk(KindAskedByMe, TaskOpen, ReviewPending, 0, kSami)
	mk(KindTeamClient, TaskOpen, ReviewPending, now+10*24*3600, kClient)
	mk(KindOnMe, TaskDone, ReviewAccepted, 0, kTeam)
	mk(KindOnMe, TaskOpen, ReviewRejected, now-3600, kTeam)
	mk(KindOnMe, TaskCancelled, ReviewAccepted, 0, kTeam)
	mk("", TaskOpen, ReviewPending, 0, kTeam) // no kind: counts as on_me

	c, err := st.CountTasks("", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := TaskCounts{OnMe: 3, AskedByMe: 1, TeamClient: 1, Done: 1, NotATask: 1, Overdue: 1, DueSoon: 1}
	if c != want {
		t.Errorf("counts %+v, want %+v", c, want)
	}
	c, _ = st.CountTasks(kSamiLID, nil)
	if c != (TaskCounts{AskedByMe: 1}) {
		t.Errorf("one chat (LID form): %+v", c)
	}
}

// TestUpdateAccepts — acting on a pending task accepts it; a rejected task
// stays rejected.
func TestUpdateAccepts(t *testing.T) {
	st := kindStore(t)
	id := rawTask(t, st, "a", kMe, kSami, kTeam)
	tk, _ := st.GetTask(id)
	tk.Status = TaskDone
	if err := st.UpdateTask(tk); err != nil {
		t.Fatal(err)
	}
	if tk, _ = st.GetTask(id); tk.ReviewStatus != ReviewAccepted {
		t.Errorf("review %q, want accepted", tk.ReviewStatus)
	}
	st.SetTaskReview(id, ReviewRejected)
	tk.Title = "edited"
	st.UpdateTask(tk)
	if tk, _ = st.GetTask(id); tk.ReviewStatus != ReviewRejected {
		t.Errorf("rejected task changed to %q", tk.ReviewStatus)
	}
}
