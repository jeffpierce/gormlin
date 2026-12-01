package artifactsvc

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestSanitizeFileName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"report.pdf", "report.pdf"},
		{"../../evil.txt", "evil.txt"},
		{`..\..\windows\system32\evil.dll`, "evil.dll"},
		{"/etc/passwd", "passwd"},
		{"..", "artifact"},
		{".", "artifact"},
		{"...", "artifact"},
		{"", "artifact"},
		{"   ", "artifact"},
		{"CON", "_CON"},
		{"con.txt", "_con.txt"},
		{"NUL.tar.gz", "_NUL.tar.gz"},
		{"aux .txt", "_aux .txt"},
		{"COM1", "_COM1"},
		{"lpt9.log", "_lpt9.log"},
		{"COM¹.txt", "_COM¹.txt"},
		{"CONSOLE.txt", "CONSOLE.txt"},
		{"COM10.txt", "COM10.txt"},
		{"trailing dots...", "trailing dots"},
		{"trailing space.txt ", "trailing space.txt"},
		{"a:b.txt", "a_b.txt"},
		{"report.txt:Zone.Identifier", "report.txt_Zone.Identifier"},
		{"what?*.txt", "what__.txt"},
		{"a\x00b.txt", "ab.txt"},
		{"line\nbreak.txt", "linebreak.txt"},
		{"invoice\u202Etxt.exe", "invoicetxt.exe"}, // right-to-left override removed
		{"a\u2066b\u2069c.txt", "abc.txt"},
		{"zero\u200bwidth.txt", "zerowidth.txt"},
		{"\ufeffbom.txt", "bom.txt"},
		{"naïve résumé.docx", "naïve résumé.docx"},
		{"bad\xffbytes.txt", "bad_bytes.txt"},
	}
	for _, c := range cases {
		if got := SanitizeFileName(c.in); got != c.want {
			t.Errorf("SanitizeFileName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSanitizeFileNameLengthCapKeepsExtension(t *testing.T) {
	long := strings.Repeat("é", 300) + ".xlsx"
	got := SanitizeFileName(long)
	if len(got) > maxFileNameBytes || !strings.HasSuffix(got, ".xlsx") || !utf8.ValidString(got) {
		t.Fatalf("capped name = %q (%d bytes)", got, len(got))
	}
	// An absurd extension is not preserved, but the cap still holds.
	got = SanitizeFileName(strings.Repeat("a", 50) + "." + strings.Repeat("b", 400))
	if len(got) > maxFileNameBytes {
		t.Fatalf("name with long extension = %d bytes", len(got))
	}
}

// Whatever goes in, what comes out is one safe path element: no separators, no
// dot-only names, no control, format or bidi characters, never empty, and
// joining it under a folder stays inside that folder.
func TestSanitizeFileNameInvariants(t *testing.T) {
	root := filepath.Join(t.TempDir(), "artifact-open", "x-v1")
	inputs := []string{"../..", "a/../../b", `a\..\..\b`, "CON.", "nul", "\u202e", "x\u202ey.txt", ". .", " .a", "a/", `a\`, "COM9 .x", "lpt1..", ":::", "<>|"}
	for _, in := range inputs {
		out := SanitizeFileName(in)
		if out == "" || out == "." || out == ".." || strings.ContainsAny(out, `/\`) || strings.HasSuffix(out, ".") || strings.HasSuffix(out, " ") {
			t.Errorf("SanitizeFileName(%q) = %q is not a safe element", in, out)
		}
		for _, r := range out {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				t.Errorf("SanitizeFileName(%q) = %q keeps %U", in, out, r)
			}
		}
		if !within(filepath.Dir(root), filepath.Join(root, out)) || filepath.Dir(filepath.Join(root, out)) != root {
			t.Errorf("%q joined escapes the folder: %q", in, filepath.Join(root, out))
		}
	}
}

func TestOpenAllowlist(t *testing.T) {
	for _, name := range []string{"setup.exe", "run.BAT", "x.ps1", "page.hta", "link.lnk", "s.js", "a.docm", "m.jar", "x.command",
		"a.rdp", "a.msc", "a.iso", "a.jnlp", "a.xbap", "a.wsc", "a.ps1xml", "a.psc1", "a.settingcontent-ms", "a.appinstaller", "a.library-ms",
		"page.html", "p.HTM", "t.svg", "d.xml", "d.rtf", "d.doc", "d.xls", "d.ppt", "a.diagcab", "a.slk", "a.iqy", "a.xlam", "a.theme", "a.ocx", "a.vhd", "a.cab", "noext", "report.pdf.exe", "x.unknownthing"} {
		if _, blocked := OpenBlocked(name); !blocked {
			t.Errorf("%s must not be launched", name)
		}
	}
	for _, name := range []string{"report.pdf", "data.xlsx", "deck.pptx", "notes.md", "image.png", "archive.zip", "clip.mp4", "tone.wav", "d.docx", "data.csv"} {
		if ext, blocked := OpenBlocked(name); blocked {
			t.Errorf("%s blocked by %s", name, ext)
		}
	}
}
