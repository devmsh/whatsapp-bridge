package db_test

import (
	"os"
	"path/filepath"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

// TestPurgeChatsContent checks that a purge removes the hidden chat's
// messages, linked rows and media files, and leaves other chats alone.
func TestPurgeChatsContent(t *testing.T) {
	st := newTestStore(t)
	dir := t.TempDir()

	hiddenFile := filepath.Join(dir, "hidden.jpg")
	thumbFile := filepath.Join(dir, "hidden_thumb.jpg")
	keepFile := filepath.Join(dir, "keep.jpg")
	for _, f := range []string{hiddenFile, thumbFile, keepFile} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	hidden := "111@s.whatsapp.net"
	hiddenLID := "999@lid"
	other := "222@s.whatsapp.net"
	msgs := []*db.Message{
		{ID: "h1", ChatJID: hidden, Content: "secret", Timestamp: 10, MediaPath: hiddenFile, ThumbnailPath: thumbFile},
		{ID: "h2", ChatJID: hiddenLID, Content: "secret too", Timestamp: 11},
		{ID: "o1", ChatJID: other, Content: "normal", Timestamp: 12, MediaPath: keepFile},
	}
	for _, m := range msgs {
		if err := st.StoreMessage(m); err != nil {
			t.Fatalf("StoreMessage(%s): %v", m.ID, err)
		}
	}
	for _, rc := range []*db.Receipt{
		{MessageID: "h1", ChatJID: hidden, SenderJID: hidden, ReceiptType: "read", Timestamp: 20},
		{MessageID: "o1", ChatJID: other, SenderJID: other, ReceiptType: "read", Timestamp: 21},
	} {
		if err := st.StoreReceipt(rc); err != nil {
			t.Fatalf("StoreReceipt: %v", err)
		}
	}

	hiddenGroup := "333@g.us"
	if err := st.StoreGroupParticipant(&db.GroupParticipant{GroupJID: hiddenGroup, JID: other}); err != nil {
		t.Fatalf("StoreGroupParticipant: %v", err)
	}
	if err := st.StoreGroupParticipant(&db.GroupParticipant{GroupJID: "444@g.us", JID: other}); err != nil {
		t.Fatalf("StoreGroupParticipant: %v", err)
	}

	res, err := st.PurgeChatsContent([]string{hidden, hiddenLID, hiddenGroup})
	if err != nil {
		t.Fatalf("PurgeChatsContent: %v", err)
	}
	if res.Messages != 2 {
		t.Errorf("deleted %d messages, want 2", res.Messages)
	}
	if res.FilesDeleted != 2 {
		t.Errorf("deleted %d files, want 2", res.FilesDeleted)
	}

	count := func(q string, args ...any) int {
		var n int
		st.DB.QueryRow(q, args...).Scan(&n)
		return n
	}
	if n := count(`SELECT COUNT(*) FROM messages WHERE chat_jid IN (?, ?)`, hidden, hiddenLID); n != 0 {
		t.Errorf("%d hidden messages left", n)
	}
	if n := count(`SELECT COUNT(*) FROM receipts WHERE chat_jid = ?`, hidden); n != 0 {
		t.Errorf("%d hidden receipts left", n)
	}
	if n := count(`SELECT COUNT(*) FROM messages WHERE chat_jid = ?`, other); n != 1 {
		t.Errorf("other chat has %d messages, want 1", n)
	}
	if n := count(`SELECT COUNT(*) FROM receipts WHERE chat_jid = ?`, other); n != 1 {
		t.Errorf("other chat has %d receipts, want 1", n)
	}
	if n := count(`SELECT COUNT(*) FROM group_participants WHERE group_jid = ?`, hiddenGroup); n != 0 {
		t.Errorf("%d members of the hidden group left", n)
	}
	if n := count(`SELECT COUNT(*) FROM group_participants WHERE group_jid = ?`, "444@g.us"); n != 1 {
		t.Errorf("other group has %d members, want 1", n)
	}
	for _, f := range []string{hiddenFile, thumbFile} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("%s still on disk", filepath.Base(f))
		}
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Errorf("other chat's file was removed: %v", err)
	}
}

// TestPurgeRemovesEmbeddings checks that a purge also removes the message
// vectors of the purged chat, and keeps those of other chats.
func TestPurgeRemovesEmbeddings(t *testing.T) {
	st := newTestStore(t)
	hidden, other := "111@s.whatsapp.net", "222@s.whatsapp.net"
	for _, m := range []*db.Message{
		{ID: "h1", ChatJID: hidden, Content: "secret", Timestamp: 10},
		{ID: "o1", ChatJID: other, Content: "normal", Timestamp: 11},
	} {
		if err := st.StoreMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	vec := []byte{0, 0, 128, 63}
	if err := st.SaveEmbeddings("m", []db.MessageEmbedding{
		{MessageID: "h1", ChatJID: hidden, Vec: vec},
		{MessageID: "o1", ChatJID: other, Vec: vec},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PurgeChatsContent([]string{hidden}); err != nil {
		t.Fatal(err)
	}
	var left []string
	rows, _ := st.DB.Query(`SELECT chat_jid FROM message_embeddings`)
	for rows.Next() {
		var j string
		rows.Scan(&j)
		left = append(left, j)
	}
	rows.Close()
	if len(left) != 1 || left[0] != other {
		t.Fatalf("vectors left: %v, want only %s", left, other)
	}
}
