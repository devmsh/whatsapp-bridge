package db_test

import (
	"os"
	"path/filepath"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

// Two messages share one file. Purging one chat must keep the file for the
// other, and the hidden-chat guard must see the hidden owner.
func TestSharedMediaFile(t *testing.T) {
	st := newTestStore(t)
	file := filepath.Join(t.TempDir(), "shared.pdf")
	if err := os.WriteFile(file, []byte("pdf"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, b := "111@s.whatsapp.net", "222@g.us"
	for _, m := range []*db.Message{
		{ID: "m1", ChatJID: a, Content: "x", Timestamp: 10, MediaPath: file, MediaSHA256: "aa"},
		{ID: "m2", ChatJID: b, Content: "x", Timestamp: 20, MediaPath: file, MediaSHA256: "aa"},
	} {
		if err := st.StoreMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	if got := st.MediaCopiesBySHA256("aa"); len(got) != 1 || got[0].MediaPath != file {
		t.Fatalf("copies = %+v", got)
	}
	if got := st.MediaCopiesBySHA256("zz"); got == nil || len(got) != 0 {
		t.Fatalf("no match must be an empty slice, got %#v", got)
	}

	// The media guard gets every chat that uses the file.
	if got := st.ChatJIDsForMediaPath(file); len(got) != 2 {
		t.Errorf("owners = %v, want both chats", got)
	}
	if got := st.ChatJIDsForMediaPath("nope"); got == nil || len(got) != 0 {
		t.Errorf("no owner must be an empty slice, got %#v", got)
	}

	// Reuse only counts files that a normal (not hidden) chat uses.
	st.HideChat(a)
	if got := st.MediaCopiesBySHA256("aa"); len(got) != 1 {
		t.Errorf("b is normal, file must still be reusable: %+v", got)
	}
	st.HideChat(b)
	if got := st.MediaCopiesBySHA256("aa"); len(got) != 0 {
		t.Errorf("all owners hidden, must not reuse: %+v", got)
	}
	st.UnhideChat(b)

	if _, err := st.PurgeChatsContent([]string{a}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("shared file was deleted while chat b still uses it")
	}
	if !st.MediaPathInUse(file) {
		t.Error("file should still be in use by m2")
	}
}

func TestDedupeMediaFiles(t *testing.T) {
	st := newTestStore(t)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "store", "documents"), 0o755)
	os.MkdirAll(filepath.Join(root, "store", "thumbnails"), 0o755)
	write := func(rel, body string) {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("store/documents/old.pdf", "same-bytes")
	write("store/documents/new.pdf", "same-bytes")
	write("store/documents/other.pdf", "diff-bytes") // same size, other content
	write("store/thumbnails/old.jpg", "thumb")
	write("store/thumbnails/new.jpg", "thumb")
	for _, m := range []*db.Message{
		{ID: "o", ChatJID: "a@g.us", Content: "x", Timestamp: 10, MediaPath: "store/documents/old.pdf", ThumbnailPath: "store/thumbnails/old.jpg"},
		{ID: "n", ChatJID: "b@g.us", Content: "x", Timestamp: 20, MediaPath: "store/documents/new.pdf", ThumbnailPath: "store/thumbnails/new.jpg"},
		{ID: "x", ChatJID: "c@g.us", Content: "x", Timestamp: 30, MediaPath: "store/documents/other.pdf"},
	} {
		if err := st.StoreMessage(m); err != nil {
			t.Fatal(err)
		}
	}

	dry, err := st.DedupeMediaFiles(root, true)
	if err != nil {
		t.Fatal(err)
	}
	if dry.FilesRemoved != 2 || dry.BytesFreed != int64(len("same-bytes")+len("thumb")) {
		t.Fatalf("dry = %+v", dry)
	}
	if _, err := os.Stat(filepath.Join(root, "store/documents/new.pdf")); err != nil {
		t.Fatal("dry-run deleted a file")
	}

	res, err := st.DedupeMediaFiles(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.FilesRemoved != 2 {
		t.Fatalf("res = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "store/documents/new.pdf")); err == nil {
		t.Error("extra copy still on disk")
	}
	for _, p := range []string{"store/documents/old.pdf", "store/thumbnails/old.jpg", "store/documents/other.pdf"} {
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			t.Errorf("%s was deleted", p)
		}
	}
	var path, thumb, sha string
	st.DB.QueryRow(`SELECT media_path, thumbnail_path, media_sha256 FROM messages WHERE id = 'n'`).Scan(&path, &thumb, &sha)
	if path != "store/documents/old.pdf" || thumb != "store/thumbnails/old.jpg" || len(sha) != 64 {
		t.Errorf("n -> %q %q %q", path, thumb, sha)
	}
	st.DB.QueryRow(`SELECT media_sha256 FROM messages WHERE id = 'o'`).Scan(&sha)
	if len(sha) != 64 {
		t.Errorf("kept copy has no hash: %q", sha)
	}

	// A second run finds nothing more to do.
	again, _ := st.DedupeMediaFiles(root, false)
	if again.FilesRemoved != 0 {
		t.Errorf("second run removed %d", again.FilesRemoved)
	}
}
