package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"whatsapp-bridge-v2/internal/db"
)

// A file shared by a hidden chat and a normal chat must open in locked mode
// (through the normal chat). A file only in a hidden chat must not.
func TestHandleMediaSharedFile(t *testing.T) {
	st, err := db.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mediaDir := t.TempDir()
	os.MkdirAll(filepath.Join(mediaDir, "documents"), 0o755)
	for _, f := range []string{"shared.pdf", "secret.pdf"} {
		if err := os.WriteFile(filepath.Join(mediaDir, "documents", f), []byte("pdf"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hidden, normal := "111@s.whatsapp.net", "222@g.us"
	for _, m := range []*db.Message{
		{ID: "h1", ChatJID: hidden, Content: "x", Timestamp: 10, MediaPath: "store/documents/shared.pdf"},
		{ID: "n1", ChatJID: normal, Content: "x", Timestamp: 20, MediaPath: "store/documents/shared.pdf"},
		{ID: "h2", ChatJID: hidden, Content: "x", Timestamp: 30, MediaPath: "store/documents/secret.pdf"},
	} {
		if err := st.StoreMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	st.HideChat(hidden)

	s := &Server{store: st, mediaDir: mediaDir, hiddenUnlocker: newHiddenUnlocker()}
	get := func(path, token string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/v2/media/"+path, nil)
		if token != "" {
			req.Header.Set("X-Hidden-Unlock", token)
		}
		rec := httptest.NewRecorder()
		s.handleMedia(rec, req)
		return rec.Code
	}

	if code := get("documents/shared.pdf", ""); code != 200 {
		t.Errorf("shared file, locked: %d, want 200", code)
	}
	if code := get("documents/secret.pdf", ""); code != 403 {
		t.Errorf("hidden-only file, locked: %d, want 403", code)
	}
	tok := s.hiddenUnlocker.Mint()
	if code := get("documents/shared.pdf", tok); code != 200 {
		t.Errorf("shared file, unlocked: %d, want 200", code)
	}
	if code := get("documents/secret.pdf", tok); code != 200 {
		t.Errorf("hidden-only file, unlocked: %d, want 200", code)
	}
	if code := get("documents/none.pdf", ""); code != 404 {
		t.Errorf("unknown file: %d, want 404", code)
	}
}
