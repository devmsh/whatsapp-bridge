package db_test

import (
	"testing"
	"time"

	"whatsapp-bridge-v2/internal/db"
)

func seedMedia(t *testing.T, st *db.Store, chat, id, mediaType, name string, ts int64) {
	t.Helper()
	if _, err := st.DB.Exec(
		`INSERT INTO messages (chat_jid, id, sender, media_type, media_path, media_filename, timestamp)
		 VALUES (?,?,?,?,?,?,?)`,
		chat, id, "s@s.whatsapp.net", mediaType, "/tmp/"+id, name, ts,
	); err != nil {
		t.Fatalf("seed message: %v", err)
	}
}

func pendingIDs(ps []db.PendingMediaMessage) map[string]bool {
	out := map[string]bool{}
	for _, p := range ps {
		out[p.MessageID] = true
	}
	return out
}

// Hidden, archived and deleted chats are never described or read, and the
// time window keeps the worker away from old history.
func TestPendingMediaForSkipsExcludedAndOld(t *testing.T) {
	st := newTestStore(t)
	now := time.Now().Unix()

	seedMedia(t, st, "live@g.us", "IMG1", "image", "", now)
	seedMedia(t, st, "secret@g.us", "IMG2", "image", "", now)
	seedMedia(t, st, "done@g.us", "IMG3", "image", "", now)
	seedMedia(t, st, "live@g.us", "IMG4", "image", "", now-90*86400)
	seedMedia(t, st, "live@g.us", "DOC1", "document", "Receipt.pdf", now)

	if _, err := st.DB.Exec(`INSERT INTO hidden_chats (chat_jid, added_at) VALUES ('secret@g.us', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO chats (jid, is_archived) VALUES ('done@g.us', 1)`); err != nil {
		t.Fatal(err)
	}

	got := pendingIDs(st.PendingMediaFor(db.PendingMediaQuery{
		Kind: "image", Since: now - 60*86400, Exclude: st.AIExcludedJIDsWithTwins(), Limit: 10,
	}))
	if !got["IMG1"] || got["IMG2"] || got["IMG3"] || got["IMG4"] || got["DOC1"] {
		t.Fatalf("images picked = %v, want only IMG1", got)
	}

	docs := st.PendingMediaFor(db.PendingMediaQuery{Kind: "document", Since: now - 60*86400, Limit: 10})
	if len(docs) != 1 || docs[0].MessageID != "DOC1" || docs[0].FileName != "Receipt.pdf" {
		t.Fatalf("documents picked = %+v, want DOC1 with its name", docs)
	}
}

// A row that just failed waits before it is tried again. Without the wait the
// drain loop picks the same broken file forever.
func TestPendingMediaForWaitsAfterError(t *testing.T) {
	st := newTestStore(t)
	now := time.Now().Unix()
	seedMedia(t, st, "live@g.us", "IMG1", "image", "", now)

	if err := st.UpsertMU(&db.MediaUnderstanding{
		ChatJID: "live@g.us", MessageID: "IMG1", Kind: db.MUDescription, Status: db.MUError, Error: "boom",
	}); err != nil {
		t.Fatal(err)
	}
	q := db.PendingMediaQuery{Kind: "image", Limit: 10}
	if got := st.PendingMediaFor(q); len(got) != 0 {
		t.Fatalf("fresh error picked again: %+v", got)
	}
	old := time.Now().Add(-db.MediaErrorRetryAfter - time.Minute).Unix()
	if _, err := st.DB.Exec(`UPDATE media_understanding SET generated_at = ?`, old); err != nil {
		t.Fatal(err)
	}
	if got := st.PendingMediaFor(q); len(got) != 1 {
		t.Fatalf("old error not retried: %+v", got)
	}
}

func TestMergeAITextDocument(t *testing.T) {
	em := db.EnrichedMedia{DocText: "Total 300 SAR"}
	cases := map[string]string{
		"[document:scan.pdf]": "[document:scan.pdf] Total 300 SAR",
		"here is the receipt": "here is the receipt\n[document text] Total 300 SAR",
		"":                    "[document] Total 300 SAR",
	}
	for content, want := range cases {
		if got := db.MergeAIText(content, "document", em); got != want {
			t.Errorf("MergeAIText(%q) = %q, want %q", content, got, want)
		}
	}
	if got := db.MergeAIText("[document:a.pdf]", "document", db.EnrichedMedia{}); got != "[document:a.pdf]" {
		t.Errorf("no text: got %q", got)
	}
}
