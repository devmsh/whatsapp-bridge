package wa

import "testing"

func TestFileExtension(t *testing.T) {
	cases := map[string]string{
		"Receipt.pdf":          ".pdf",
		"report.final.DOCX":    ".DOCX",
		"noext":                ".bin",
		"a./../../../.env":     ".env", // only the last part: letters, no slash
		"a.pdf/../../x":        ".bin",
		"x.toolongextension":   ".bin",
		"x.":                   ".bin",
		"x.p d f":              ".bin",
		"x.ملف":                ".bin",
		"../../etc/passwd.txt": ".txt",
	}
	for in, want := range cases {
		if got := fileExtension(in, ".bin"); got != want {
			t.Errorf("fileExtension(%q) = %q, want %q", in, got, want)
		}
	}
}
