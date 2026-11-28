package doctext

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnclearName(t *testing.T) {
	cases := []struct {
		name    string
		unclear bool
	}{
		// Unclear: the name tells nothing the task tracker can use.
		{"Receipt.pdf", true},
		{"IMG_1234.pdf", true},
		{"document.docx", true},
		{"scan.pdf", true},
		{"file (2).pdf", true},
		{"20261123_2121110.pdf", true},
		{"TransferReceipt.pdf", true},
		{"scan@arcom.com.sa_20261123_2121110.pdf", true},
		{"invoice-0042.pdf", true},
		{"3B02D924B1B7A05AAFC6.pdf", true},
		{"ايصال تحويل.pdf", true},
		{"فاتورة (1).pdf", true},
		{"New Document 2026-11-02.docx", true},
		{"", true},
		{".pdf", true},

		// Clear: the name already says what the file is about.
		{"ADM Building Detailed Scope of work.pdf", false},
		{"Agentic-Workspace-Proposal.pdf", false},
		{"POC to be Signed (1) (2) (1).pdf", false},
		{"The model - due diligence for Alaa (2026-11-23).xlsx", false},
		{"admin_coverage_2026-11-26.csv", false},
		{"proof-of-address.png", false},
		{"سجل بالانس جديد.pdf", false},
		{"قرار مجلس الادارة .docx", false},
		{"LuberefBriefScopeofWork_20260208071913.015_X.pdf", false},
		{"meeting-2026-11-23-transcript.txt", false},
	}
	for _, c := range cases {
		if got := UnclearName(c.name); got != c.unclear {
			t.Errorf("UnclearName(%q) = %v, want %v", c.name, got, c.unclear)
		}
	}
}

func TestKindOf(t *testing.T) {
	cases := map[string]Kind{
		"a.pdf": KindPDF, "a.TXT": KindText, "a.csv": KindText, "a.docx": KindRich,
		"a.rtf": KindRich, "a.xlsx": KindXLSX, "a.jpg": KindImage, "a.zip": KindNone,
	}
	for name, want := range cases {
		if got := KindOf(name, ""); got != want {
			t.Errorf("KindOf(%q) = %v, want %v", name, got, want)
		}
	}
	if got := KindOf("noext", "application/pdf"); got != KindPDF {
		t.Errorf("mime fallback: got %v", got)
	}
}

func TestReadTextClips(t *testing.T) {
	p := filepath.Join(t.TempDir(), "file.txt")
	body := "Amount:   1,250 SAR\n\n" + strings.Repeat("x ", 2000)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(context.Background(), p, KindText)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "Amount: 1,250 SAR x") {
		t.Errorf("white space not folded: %q", got[:40])
	}
	if n := len([]rune(got)); n > MaxRunes+1 {
		t.Errorf("not clipped: %d runes", n)
	}
	if _, err := Read(context.Background(), p, KindNone); err != ErrNoReader {
		t.Errorf("KindNone: want ErrNoReader, got %v", err)
	}
}
