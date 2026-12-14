package db_test

import (
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
)

const archDay = int64(24 * 3600)

// newArchiveTask makes a task. With msgTS > 0 its origin message exists and
// was sent at msgTS. createdAt sets the task's own created_at.
func newArchiveTask(t *testing.T, st *db.Store, msgID string, msgTS, createdAt int64, status string) int64 {
	t.Helper()
	chat := "120363000000000001@g.us"
	if msgTS > 0 {
		if _, err := st.DB.Exec(`INSERT INTO messages (chat_jid, id, sender, content, timestamp)
			VALUES (?,?,?,?,?)`, chat, msgID, "15550001111@s.whatsapp.net", "Please send the report", msgTS); err != nil {
			t.Fatal(err)
		}
	}
	task, err := st.CreateTask(&db.Task{Title: "Send the report to Sami", Status: status,
		OriginChatJID: chat, OriginMessageID: msgID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE tasks SET created_at = ? WHERE id = ?`, createdAt, task.ID); err != nil {
		t.Fatal(err)
	}
	return task.ID
}

func statusOf(t *testing.T, st *db.Store, id int64) string {
	t.Helper()
	got, err := st.GetTask(id)
	if err != nil || got == nil {
		t.Fatalf("GetTask(%d): %v", id, err)
	}
	return got.Status
}

func TestArchiveStaleTasks(t *testing.T) {
	st := newTestStore(t)
	now := time.Now().Unix()

	// Old message, but the task row is new: age comes from the message.
	old := newArchiveTask(t, st, "M1", now-100*archDay, now, db.TaskOpen)
	// Young message, but the task row is old: it stays open.
	young := newArchiveTask(t, st, "M2", now-10*archDay, now-200*archDay, db.TaskInProgress)
	// Done tasks are never touched.
	done := newArchiveTask(t, st, "M3", now-300*archDay, now-300*archDay, db.TaskDone)
	// No message at all: age comes from created_at.
	noMsgOld := newArchiveTask(t, st, "", 0, now-95*archDay, db.TaskOpen)
	noMsgYoung := newArchiveTask(t, st, "", 0, now-5*archDay, db.TaskOpen)

	n, err := st.ArchiveStaleTasks(now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("archived %d tasks, want 2", n)
	}
	for id, want := range map[int64]string{
		old: db.TaskArchived, young: db.TaskInProgress, done: db.TaskDone,
		noMsgOld: db.TaskArchived, noMsgYoung: db.TaskOpen,
	} {
		if got := statusOf(t, st, id); got != want {
			t.Errorf("task %d: status %q, want %q", id, got, want)
		}
	}
	got, _ := st.GetTask(old)
	if got.ArchivedAt != now {
		t.Errorf("archived_at = %d, want %d", got.ArchivedAt, now)
	}

	// Archived tasks are hidden from the default list and the counts.
	list, err := st.ListTasksFiltered(db.TaskFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range list {
		if x.Status == db.TaskArchived {
			t.Errorf("default list shows archived task %d", x.ID)
		}
	}
	arch, _ := st.ListTasksFiltered(db.TaskFilter{Status: db.TaskArchived})
	if len(arch) != 2 {
		t.Errorf("archived list has %d tasks, want 2", len(arch))
	}
	c, err := st.CountTasks("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Archived != 2 || c.OnMe != 2 {
		t.Errorf("counts: archived=%d on_me=%d, want 2 and 2", c.Archived, c.OnMe)
	}

	// Bring back: open again, with 90 new days.
	ok, err := st.BringBackTask(old)
	if err != nil || !ok {
		t.Fatalf("BringBackTask: ok=%v err=%v", ok, err)
	}
	got, _ = st.GetTask(old)
	if got.Status != db.TaskOpen || got.RevivedAt == 0 || got.ArchivedAt != 0 {
		t.Fatalf("after bring back: status=%q revived_at=%d archived_at=%d", got.Status, got.RevivedAt, got.ArchivedAt)
	}
	if n, _ := st.ArchiveStaleTasks(time.Now().Unix()); n != 0 {
		t.Errorf("sweep after bring back archived %d tasks, want 0", n)
	}
	if s := statusOf(t, st, old); s != db.TaskOpen {
		t.Errorf("brought-back task status %q, want open", s)
	}
	// 91 days after the bring back it is old again.
	if n, _ := st.ArchiveStaleTasks(got.RevivedAt + 91*archDay); n != 3 {
		t.Errorf("sweep 91 days after bring back archived %d, want 3 (all open ones)", n)
	}

	// Bringing back a task that is not archived changes nothing.
	if ok, _ := st.BringBackTask(done); ok {
		t.Error("BringBackTask on an open task said ok")
	}
}

// Setting the status from archived to open through UpdateTask is also a
// bring back: the next sweep must not archive it again.
func TestUpdateTaskFromArchivedRevives(t *testing.T) {
	st := newTestStore(t)
	now := time.Now().Unix()
	id := newArchiveTask(t, st, "M9", now-120*archDay, now-120*archDay, db.TaskOpen)
	if n, _ := st.ArchiveStaleTasks(now); n != 1 {
		t.Fatalf("archived %d, want 1", n)
	}
	task, _ := st.GetTask(id)
	task.Status = db.TaskOpen
	if err := st.UpdateTask(task); err != nil {
		t.Fatal(err)
	}
	task, _ = st.GetTask(id)
	if task.RevivedAt == 0 || task.ArchivedAt != 0 {
		t.Fatalf("revived_at=%d archived_at=%d after reopen", task.RevivedAt, task.ArchivedAt)
	}
	if n, _ := st.ArchiveStaleTasks(time.Now().Unix()); n != 0 {
		t.Errorf("sweep after reopen archived %d, want 0", n)
	}
	// A plain edit of an open task does not touch revived_at.
	before := task.RevivedAt
	task.Title = "Send the report to Sami today"
	st.UpdateTask(task)
	task, _ = st.GetTask(id)
	if task.RevivedAt != before {
		t.Errorf("edit changed revived_at from %d to %d", before, task.RevivedAt)
	}
}
