package wa

import (
	"os"
	"path/filepath"
	"testing"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"

	"whatsapp-bridge-v2/internal/db"
)

type fakeCopies map[string][]db.MediaCopy

func (f fakeCopies) MediaCopiesBySHA256(sha string) []db.MediaCopy { return f[sha] }

// A second message with the same file hash must reuse the first file and
// not download (the client is nil, so a download would fail).
func TestDownloadMediaReusesSameHash(t *testing.T) {
	base := t.TempDir()
	first := filepath.Join(base, "documents", "FIRST.pdf")
	os.MkdirAll(filepath.Dir(first), 0o755)
	if err := os.WriteFile(first, []byte("pdf bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	sha := []byte{0xab, 0xcd}
	msg := &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
		Mimetype: proto.String("application/pdf"), FileName: proto.String("a.pdf"),
		FileLength: proto.Uint64(9), FileSHA256: sha,
	}}
	copies := fakeCopies{"abcd": {{MediaPath: filepath.Join(base, "missing.pdf")}, {MediaPath: first}}}

	info := DownloadMedia(nil, msg, "SECOND", base, DefaultMediaPolicy(), copies, waLog.Noop)
	if info == nil || info.Path != first {
		t.Fatalf("path = %+v, want %s", info, first)
	}
	if info.SHA256 != "abcd" {
		t.Errorf("sha = %q", info.SHA256)
	}
	if _, err := os.Stat(filepath.Join(base, "documents", "SECOND.pdf")); err == nil {
		t.Error("a second file was written")
	}

	// No copy on disk: no reuse, and with no client we get metadata only.
	info = DownloadMedia(nil, msg, "THIRD", base, DefaultMediaPolicy(), fakeCopies{}, waLog.Noop)
	if info == nil || info.Path != "" || info.SHA256 != "abcd" {
		t.Fatalf("want metadata only with sha, got %+v", info)
	}
}
