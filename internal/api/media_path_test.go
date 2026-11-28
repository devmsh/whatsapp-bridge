package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSafeMediaPath(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"images", "documents"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p string) string {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write(filepath.Join(root, "documents", "A1.pdf"))
	secret := write(filepath.Join(root, ".env"))
	link := filepath.Join(root, "images", "L1.jpg")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}

	if _, err := safeMediaPath(root, good); err != nil {
		t.Errorf("good path refused: %v", err)
	}
	bad := []string{
		filepath.Join(root, "documents", "A2.", "..", "..", ".env"), // climbs out
		secret, // outside the media folders
		link,   // a link that points out
		"",
		filepath.Join(root, "documents", "missing.pdf"),
	}
	for _, p := range bad {
		if got, err := safeMediaPath(root, p); err == nil {
			t.Errorf("safeMediaPath(%q) = %q, want an error", p, got)
		}
	}
}
