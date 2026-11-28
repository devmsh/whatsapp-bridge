// Package doctext reads the text inside a WhatsApp file, but only when the
// file name says too little.
//
// A name like "Receipt.pdf" or "IMG_1234.pdf" does not tell the task tracker
// what the file proves. The words inside do. A name like
// "ADM Building Detailed Scope of work.pdf" already says enough, so it is not
// read. Everything here is local: no AI, no network.
package doctext

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// MaxRunes is how much text is kept from one file.
const MaxRunes = 1500

// genericWords say nothing about what a file is about. A name made only of
// these words, numbers and dates is "unclear". All lower case.
var genericWords = map[string]bool{
	// files and pictures
	"file": true, "files": true, "document": true, "documents": true, "doc": true, "docs": true,
	"scan": true, "scanned": true, "scanner": true, "camscanner": true, "img": true, "image": true,
	"images": true, "photo": true, "photos": true, "pic": true, "picture": true, "screenshot": true,
	"screen": true, "shot": true, "dsc": true, "dcim": true, "pxl": true, "mmexport": true,
	"export": true, "exported": true, "attachment": true, "attached": true, "download": true,
	"downloads": true, "upload": true, "page": true, "pages": true, "print": true, "printed": true,
	"pdf": true, "copy": true, "new": true, "untitled": true, "final": true, "draft": true,
	"version": true, "ver": true, "rev": true, "edit": true, "edited": true, "whatsapp": true,
	"wa": true, "the": true, "and": true, "of": true, "for": true, "from": true, "to": true,
	"com": true, "net": true, "org": true, "www": true, "http": true, "https": true,
	// money and paperwork words that need the text to mean anything
	"receipt": true, "receipts": true, "invoice": true, "invoices": true, "bill": true,
	"payment": true, "transfer": true, "transaction": true, "statement": true, "bank": true,
	"quote": true, "quotation": true, "order": true, "contract": true, "agreement": true,
	"form": true, "letter": true, "report": true, "proposal": true, "signed": true, "sign": true,
	// Arabic
	"ملف": true, "مستند": true, "مستندات": true, "صورة": true, "صوره": true, "سكان": true,
	"جديد": true, "نسخة": true, "نسخه": true, "فاتورة": true, "فاتوره": true, "ايصال": true,
	"إيصال": true, "وصل": true, "سند": true, "تحويل": true, "حوالة": true, "حواله": true,
	"عقد": true, "عرض": true, "طلب": true, "نموذج": true, "خطاب": true, "تقرير": true,
	"كشف": true, "حساب": true, "مرفق": true,
}

var (
	emailRe  = regexp.MustCompile(`[^\s@]+@[^\s@]+\.[A-Za-z]{2,}`)
	camelRe  = regexp.MustCompile(`([a-z])([A-Z])`)
	spacesRe = regexp.MustCompile(`\s+`)
)

// UnclearName reports whether a file name says too little about the file, so
// its text is worth reading. It is unclear when, after numbers, dates, copy
// marks like "(2)" and generic words are taken away, no real word is left.
func UnclearName(name string) bool {
	stem := strings.TrimSpace(name)
	if ext := filepath.Ext(stem); ext != "" && utf8.RuneCountInString(ext) <= 6 {
		stem = strings.TrimSuffix(stem, ext)
	}
	if stem == "" {
		return true
	}
	// "scan@arcom.com.sa_2026..." — a scanner's mail address names the
	// machine, not the paper.
	stem = emailRe.ReplaceAllString(stem, " ")
	// "TransferReceipt" → "Transfer Receipt"
	stem = camelRe.ReplaceAllString(stem, "$1 $2")

	words := strings.FieldsFunc(stem, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.Mn, r)
	})
	for _, w := range words {
		if meaningful(w) {
			return false
		}
	}
	return true
}

// meaningful is a word that tells something: only letters, at least three of
// them, and not a generic word. "3B02D924" and "IMG" are not.
func meaningful(w string) bool {
	letters := 0
	for _, r := range w {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.Is(unicode.Mn, r): // Arabic short vowel marks
		default:
			return false // has a digit: a code or a date, not a word
		}
	}
	if letters < 3 {
		return false
	}
	return !genericWords[strings.ToLower(w)]
}

// Kind is how a file can be read.
type Kind int

const (
	KindNone  Kind = iota // no local way to read it
	KindText              // plain text: read the bytes
	KindPDF               // pdftotext
	KindRich              // macOS textutil: doc, docx, rtf, odt, html
	KindXLSX              // the shared strings inside the zip
	KindImage             // a picture sent as a file: needs the image describer
)

// KindOf picks the reader from the file name, then the mime type.
func KindOf(name, mime string) Kind {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf":
		return KindPDF
	case ".txt", ".csv", ".tsv", ".md", ".json", ".log":
		return KindText
	case ".doc", ".docx", ".rtf", ".odt", ".html", ".htm", ".webarchive":
		return KindRich
	case ".xlsx":
		return KindXLSX
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		return KindImage
	}
	mime = strings.ToLower(mime)
	switch {
	case mime == "application/pdf":
		return KindPDF
	case strings.HasPrefix(mime, "text/plain"), strings.HasPrefix(mime, "text/csv"):
		return KindText
	case strings.HasPrefix(mime, "text/html"), strings.Contains(mime, "wordprocessingml"),
		mime == "application/msword", mime == "application/rtf":
		return KindRich
	case strings.Contains(mime, "spreadsheetml"):
		return KindXLSX
	case strings.HasPrefix(mime, "image/"):
		return KindImage
	}
	return KindNone
}

// ErrNoReader means the file type has no local reader.
var ErrNoReader = fmt.Errorf("no local reader for this file type")

// Read returns up to MaxRunes of the file's text, with the white space
// folded. An empty result with no error means the file has no text layer
// (for example a scanned PDF).
func Read(ctx context.Context, path string, kind Kind) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var raw []byte
	var err error
	switch kind {
	case KindText:
		raw, err = readHead(path, 64*1024)
	case KindPDF:
		// The first 3 pages hold the amount, the parties and the date.
		raw, err = exec.CommandContext(ctx, tool("PDFTOTEXT_BIN", "pdftotext", "/opt/homebrew/bin/pdftotext"),
			"-l", "3", "-enc", "UTF-8", "-q", path, "-").Output()
	case KindRich:
		raw, err = exec.CommandContext(ctx, "/usr/bin/textutil", "-convert", "txt", "-stdout", path).Output()
	case KindXLSX:
		raw, err = limitedOutput(exec.CommandContext(ctx, "/usr/bin/unzip", "-p", path, "xl/sharedStrings.xml"), 256*1024)
		if err == nil {
			raw = []byte(xmlText(string(raw)))
		}
	default:
		return "", ErrNoReader
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	return Clip(string(raw), MaxRunes), nil
}

// bidiMarks are direction control marks that pdftotext puts around Arabic
// runs. They are invisible and only waste the model's attention.
var bidiMarks = strings.NewReplacer(
	"\u200e", "", "\u200f", "", "\u202a", "", "\u202b", "", "\u202c", "", "\u202d", "", "\u202e", "",
	"\u2066", "", "\u2067", "", "\u2068", "", "\u2069", "",
)

// Clip cleans the text and keeps at most n runes. NFKC turns Arabic
// "presentation forms" (the shaped letters some PDFs store) back into
// normal letters, and the white space is folded.
func Clip(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	s = norm.NFKC.String(bidiMarks.Replace(s))
	s = strings.TrimSpace(spacesRe.ReplaceAllString(s, " "))
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

var (
	xmlCellRe = regexp.MustCompile(`</t>`)
	xmlTagRe  = regexp.MustCompile(`<[^>]+>`)
)

// xmlText turns xlsx shared strings into plain words, one cell per space.
func xmlText(x string) string {
	x = xmlCellRe.ReplaceAllString(x, " ")
	x = xmlTagRe.ReplaceAllString(x, "")
	r := strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'")
	return r.Replace(x)
}

// limitedOutput runs cmd and keeps at most n bytes of its output, then stops
// it. A huge sheet must not fill the memory just to keep 1,500 characters.
func limitedOutput(cmd *exec.Cmd, n int64) ([]byte, error) {
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	b, readErr := io.ReadAll(io.LimitReader(out, n))
	if int64(len(b)) >= n {
		cmd.Process.Kill()
		cmd.Wait()
		return b, nil
	}
	if err := cmd.Wait(); err != nil {
		return nil, err
	}
	return b, readErr
}

func readHead(path string, n int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	k, err := f.Read(buf)
	if k == 0 && err != nil {
		return nil, err
	}
	return buf[:k], nil
}

// tool finds a command: env override, then PATH, then a known place.
func tool(env, name, fallback string) string {
	if v := os.Getenv(env); v != "" {
		return v
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return fallback
}
