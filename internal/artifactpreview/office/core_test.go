package office

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"testing"
	"time"
)

func makeZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, data := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestArchiveRejectsSlipAndCompressionBomb(t *testing.T) {
	for name, data := range map[string][]byte{
		"../outside": []byte("bad"),
		"huge.xml":   bytes.Repeat([]byte("A"), 2<<20),
	} {
		_, err := readArchive(context.Background(), bytes.NewReader(makeZip(t, map[string][]byte{name: data})))
		var pe *Error
		if !errors.As(err, &pe) || pe.Code != ErrArchiveInvalid && pe.Code != ErrArchiveLimit {
			t.Fatalf("entry %q: expected typed safe-archive error, got %v", name, err)
		}
	}
}

func TestRelationshipsNeverFetchExternalTargets(t *testing.T) {
	data := []byte(`<Relationships><Relationship Id="r1" Target="https://example.invalid/never" TargetMode="External"/></Relationships>`)
	rels, err := parseRelationships(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := rels["r1"]; got.Mode != "External" || got.Target != "https://example.invalid/never" {
		t.Fatalf("external target should remain inert metadata: %#v", got)
	}
}

func TestXMLRejectsEntityDeclarationsAndHonorsContext(t *testing.T) {
	if err := tokens([]byte(`<!DOCTYPE x [<!ENTITY e "expanded">]><x>&e;</x>`), func(_ xml.Token) error { return nil }); err == nil {
		t.Fatal("expected XML directive rejection")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := readArchive(ctx, bytes.NewReader(makeZip(t, map[string][]byte{"x": []byte("x")})))
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != ErrDeadline {
		t.Fatalf("expected deadline error, got %v", err)
	}
}

func TestSVGColorValuesRejectMarkup(t *testing.T) {
	for _, input := range []string{`"/><script`, `#"><x>`, `javascript`, `NaN123`} {
		if pptRGB(input) != "" || odpColor(input) != "" {
			t.Fatalf("accepted non-hex color %q", input)
		}
	}
}

func TestWideOfficeXMLRejectedBeforeTreeExpansion(t *testing.T) {
	_, err := readNode(bytes.Repeat([]byte("x"), 6<<20))
	var preview *Error
	if !errors.As(err, &preview) || preview.Code != ErrArchiveLimit {
		t.Fatalf("expected typed XML-size bound, got %v", err)
	}
}

func TestLargeRunTraversalHonorsDeadline(t *testing.T) {
	runs := make([]node, 400_000)
	content := make([]nodeContent, len(runs))
	for i := range runs {
		runs[i] = node{Text: "x"}
		content[i] = nodeContent{child: &runs[i]}
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Millisecond))
	defer cancel()
	_, err := nodeTextContext(ctx, node{Content: content})
	var preview *Error
	if !errors.As(err, &preview) || preview.Code != ErrDeadline {
		t.Fatalf("expected deadline during 400k-run traversal, got %v", err)
	}
}
