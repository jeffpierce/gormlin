package objectserve

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRange(t *testing.T) {
	const size = 1000
	cases := []struct {
		header         string
		start, length  int64
		partial, valid bool
	}{
		{"", 0, 1000, false, true},
		{"bytes=0-", 0, 1000, true, true},
		{"bytes=0-0", 0, 1, true, true},
		{"bytes=100-199", 100, 100, true, true},
		{"bytes=900-5000", 900, 100, true, true},
		{"bytes=-100", 900, 100, true, true},
		{"bytes=-5000", 0, 1000, true, true},
		{"bytes=1000-", 0, 0, false, false},
		{"bytes=2000-3000", 0, 0, false, false},
		{"bytes=-0", 0, 0, false, false},
		{"bytes=0-1,5-9", 0, 1000, false, true}, // multi-range is ignored, whole object served
		{"bytes=9-1", 0, 1000, false, true},
		{"items=0-1", 0, 1000, false, true},
		{"bytes=a-b", 0, 1000, false, true},
	}
	for _, c := range cases {
		r, ok := ParseRange(c.header, size)
		if ok != c.valid || (ok && (r.Start != c.start || r.Length != c.length || r.Partial != c.partial)) {
			t.Errorf("ParseRange(%q) = %+v ok=%v, want start=%d len=%d partial=%v ok=%v", c.header, r, ok, c.start, c.length, c.partial, c.valid)
		}
	}
	if got := (Range{Start: 5, Length: 10}).ContentRange(100); got != "bytes 5-14/100" {
		t.Errorf("ContentRange = %q", got)
	}
}

func TestOpenValidatesAddressAndFileKind(t *testing.T) {
	root := t.TempDir()
	body := []byte("hello object")
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	dir := filepath.Join(root, "sha256", digest[:2], digest[2:4])
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, digest), body, 0o600); err != nil {
		t.Fatal(err)
	}
	obj, err := Open(root, digest)
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Close()
	if obj.Size != int64(len(body)) || string(obj.Prefix(5)) != "hello" {
		t.Fatalf("object = size %d prefix %q", obj.Size, obj.Prefix(5))
	}
	for _, bad := range []string{"", "../x", strings.Repeat("A", 64), strings.Repeat("g", 64), digest[:63]} {
		if _, err := Open(root, bad); err != ErrInvalid {
			t.Errorf("Open(%q) err = %v, want ErrInvalid", bad, err)
		}
	}
	if _, err := Open(root, strings.Repeat("a", 64)); err != ErrNotFound {
		t.Errorf("missing object err = %v", err)
	}
	// A directory where an object should be is not served.
	dd := strings.Repeat("b", 64)
	if err := os.MkdirAll(filepath.Join(root, "sha256", "bb", "bb", dd), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root, dd); err != ErrNotFile {
		t.Errorf("directory err = %v", err)
	}
}

func TestDigestFromParts(t *testing.T) {
	d := strings.Repeat("ab", 32)
	if got, ok := DigestFromParts([]string{"sha256", "ab", "ab", d}); !ok || got != d {
		t.Fatalf("valid parts rejected")
	}
	for _, parts := range [][]string{
		{"sha256", "ab", "ab"},
		{"sha1", "ab", "ab", d},
		{"sha256", "ab", "cd", d},
		{"sha256", "..", "ab", d},
		{"sha256", "ab", "ab", strings.ToUpper(d)},
	} {
		if _, ok := DigestFromParts(parts); ok {
			t.Errorf("parts %v accepted", parts)
		}
	}
}

func TestSniffMIME(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	if got := SniffMIME(png, false); got != "image/png" {
		t.Errorf("png = %q", got)
	}
	if got := SniffMIME([]byte("%PDF-1.7\n%\xe2\xe3"), true); got != "application/pdf" {
		t.Errorf("pdf = %q", got)
	}
	if got := SniffMIME([]byte(" \n<html><script>"), false); got != "application/octet-stream" {
		t.Errorf("markup = %q", got)
	}
	if got := SniffMIME([]byte("plain words"), false); got != "text/plain; charset=utf-8" {
		t.Errorf("text = %q", got)
	}
	if got := SniffMIME([]byte("<?xml version=\"1.0\"?>\n<!-- c -->\n<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"10\">"), false); got != SVGMIME {
		t.Errorf("svg = %q", got)
	}
	for _, notSVG := range []string{"<html><svg></svg></html>", "<svgx>", "<svg", "<?xml?><script>"} {
		if got := SniffMIME([]byte(notSVG), false); got != "application/octet-stream" {
			t.Errorf("%q labelled %q", notSVG, got)
		}
	}
	cut := append([]byte("caf"), 0xc3) // rune split by the prefix window
	if got := SniffMIME(cut, false); got != "application/octet-stream" {
		t.Errorf("complete invalid utf-8 = %q", got)
	}
	if got := SniffMIME(cut, true); got != "text/plain; charset=utf-8" {
		t.Errorf("truncated prefix = %q", got)
	}
	if got := SniffMIME([]byte("a\x00b"), false); got != "application/octet-stream" {
		t.Errorf("control byte = %q", got)
	}
}
