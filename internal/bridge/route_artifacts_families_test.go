package bridge

import (
	"bytes"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objectserve"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// objectBytes reads the stored bytes behind a gormlin-objects URI the way the
// shell would serve them: by digest, under the objects root.
func (h *artifactHarness) objectBytes(uri string) []byte {
	h.t.Helper()
	const prefix = "gormlin-objects://"
	if !strings.HasPrefix(uri, prefix) {
		h.t.Fatalf("not an object uri: %q", uri)
	}
	digest, ok := objectserve.DigestFromParts(strings.Split(strings.TrimPrefix(uri, prefix), "/"))
	if !ok {
		h.t.Fatalf("malformed object uri: %q", uri)
	}
	b, err := os.ReadFile(filepath.Join(h.root, "objects", "sha256", digest[:2], digest[2:4], digest))
	if err != nil {
		h.t.Fatal(err)
	}
	return b
}

func TestArtifactsPreviewEveryFamily(t *testing.T) {
	h := newArtifactHarness(t)
	tgzPlain, tgz := fixtureTarGz(t)
	zipped := fixtureZip(t, map[string][]byte{"docs/a.txt": []byte("alpha"), "docs/b.txt": []byte("bravo!")})
	long := strings.Repeat("line of text\n", 3000) // 39 KB: over the inline cap

	type tc struct {
		name, family, media, filename string
		data                          []byte
		check                         func(t *testing.T, r seam.ArtifactsPreviewReply)
	}
	object := func(media string) func(*testing.T, seam.ArtifactsPreviewReply) {
		return func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if r.Kind != seam.ArtifactPreviewObject || r.MediaType != media || !strings.HasPrefix(r.URI, "gormlin-objects://sha256/") || r.URI != r.Receipt.URI {
				t.Fatalf("object preview: %+v", r)
			}
		}
	}
	cases := []tc{
		{"image", "image", "image/png", "pic.png", fixturePNG(t), object("image/png")},
		{"svg", "svg", "image/svg+xml", "d.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), object("image/svg+xml")},
		{"html", "html", "text/html", "p.html", []byte("<p>hi</p>"), object("text/html")},
		{"mermaid", "mermaid", "text/plain", "g.mmd", []byte("graph TD; A-->B"), object("text/plain")},
		{"audio", "audio", "audio/mpeg", "s.mp3", []byte("ID3\x03\x00audio"), object("audio/mpeg")},
		{"video", "video", "video/mp4", "c.mp4", []byte("\x00\x00\x00\x18ftypmp42video"), object("video/mp4")},
		{"markdown", "markdown", "text/markdown", "r.md", []byte("# Title\n\nbody"), func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if r.Kind != seam.ArtifactPreviewText || r.Text != "# Title\n\nbody" || r.Truncated {
				t.Fatalf("markdown: %+v", r)
			}
		}},
		{"code", "code", "text/x-go", "main.go", []byte("package main\n"), func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if r.Kind != seam.ArtifactPreviewText || r.Text != "package main\n" {
				t.Fatalf("code: %+v", r)
			}
		}},
		{"text capped", "text", "text/plain", "big.txt", []byte(long), func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if r.Kind != seam.ArtifactPreviewText || !r.Truncated || len(r.Text) != 16<<10 {
				t.Fatalf("inline text should be cut at 16 KiB and flagged: truncated=%v len=%d", r.Truncated, len(r.Text))
			}
		}},
		{"spreadsheet csv", "spreadsheet", "text/csv", "t.csv", []byte("a,b\n1,2\n3,4\n"), func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if r.Kind != seam.ArtifactPreviewSpreadsheet || len(r.Rows) != 3 || r.ColCount != 2 || strings.Join(r.Columns, "") != "AB" || r.Rows[2][1] != "4" {
				t.Fatalf("csv: %+v", r)
			}
		}},
		{"spreadsheet xlsx", "spreadsheet", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "t.xlsx", fixtureXLSX(t), func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if r.Kind != seam.ArtifactPreviewSpreadsheet || len(r.Sheets) != 2 || r.Sheets[1].Name != "Totals" || len(r.Rows) != 10 || !r.Truncated || strings.Join(r.Columns, "") != "ABC" || r.Rows[0][0] != "r1c1" {
				t.Fatalf("xlsx inline window: sheets=%+v rows=%d truncated=%v columns=%v", r.Sheets, len(r.Rows), r.Truncated, r.Columns)
			}
		}},
		{"pdf", "pdf", "application/pdf", "d.pdf", fixturePDF(3), func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if r.Kind != seam.ArtifactPreviewPDF || r.PageCount != 3 || len(r.Pages) != 1 || r.FirstPage != 1 {
				t.Fatalf("pdf inline: %+v", r)
			}
			if _, err := png.Decode(bytes.NewReader(h.objectBytes(r.Pages[0]))); err != nil {
				t.Fatalf("page 1 is not a PNG: %v", err)
			}
		}},
		{"document docx", "document", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "p.docx", fixtureDOCX(t), func(t *testing.T, r seam.ArtifactsPreviewReply) {
			before, pic, after := strings.Index(r.HTML, "Before the picture"), strings.Index(r.HTML, `src="data:image/png;base64,`), strings.Index(r.HTML, "After the picture")
			if r.Kind != seam.ArtifactPreviewDocument || !(before >= 0 && before < pic && pic < after) || strings.Contains(r.HTML, `src="gormlin-image:`) {
				t.Fatalf("docx images must sit inline as data: URIs where they belong: %s", r.HTML)
			}
			if r.Fidelity == "" {
				t.Fatalf("document preview carries no fidelity: %+v", r)
			}
		}},
		{"presentation pptx", "presentation", "application/vnd.openxmlformats-officedocument.presentationml.presentation", "d.pptx", fixturePPTX(t), func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if r.Kind != seam.ArtifactPreviewPresentation || len(r.Slides) != 2 || r.Width <= 0 || r.Height <= 0 || r.Fidelity == "" {
				t.Fatalf("pptx: %+v", r)
			}
			if svg := h.objectBytes(r.Slides[0]); !bytes.Contains(svg, []byte("<svg")) || !bytes.Contains(svg, []byte("First")) {
				t.Fatalf("slide 1 object is not the slide SVG: %.200s", svg)
			}
			if objectserve.SniffMIME(h.objectBytes(r.Slides[0]), false) != objectserve.SVGMIME {
				t.Fatal("slide objects must be served as image/svg+xml so <img> can draw them")
			}
		}},
		{"archive zip", "archive", "application/zip", "a.zip", zipped, func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if r.Kind != seam.ArtifactPreviewArchive || len(r.Entries) != 2 || r.TotalEntries != 2 || r.Entries[1].Size+r.Entries[0].Size != 11 {
				t.Fatalf("zip listing: %+v", r)
			}
		}},
		{"archive tar", "archive", "application/x-tar", "a.tar", tgzPlain, func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if len(r.Entries) != 2 || r.Entries[0].Name != "a/one.txt" || r.Entries[0].Size != 5 {
				t.Fatalf("tar listing: %+v", r)
			}
		}},
		{"archive tgz", "archive", "application/gzip", "a.tar.gz", tgz, func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if len(r.Entries) != 2 || r.Entries[1].Name != "a/two.txt" {
				t.Fatalf("tar.gz listing: %+v", r)
			}
		}},
		{"file", "file", "application/octet-stream", "blob.bin", []byte{0, 1, 2, 3}, func(t *testing.T, r seam.ArtifactsPreviewReply) {
			if r.Kind != seam.ArtifactPreviewFile {
				t.Fatalf("file: %+v", r)
			}
		}},
	}
	seen := map[string]bool{}
	for _, c := range cases {
		rc := h.seed("conv-1", c.family, c.media, c.filename, c.name, c.data)
		r := h.preview(rc.ID, 0, seam.ArtifactPreviewInline, nil)
		if !r.OK || r.Failure != nil || r.Receipt.ID != rc.ID || r.Receipt.Family != seam.ArtifactFamily(c.family) {
			t.Fatalf("%s: preview failed: %+v", c.name, r)
		}
		c.check(t, r)
		seen[c.family] = true
	}
	for _, f := range []string{"image", "svg", "html", "mermaid", "markdown", "code", "text", "spreadsheet", "pdf", "document", "presentation", "audio", "video", "archive", "file"} {
		if !seen[f] {
			t.Errorf("family %s has no preview test", f)
		}
	}
}

func TestArtifactsPreviewPDFPagingAndCache(t *testing.T) {
	h := newArtifactHarness(t)
	rc := h.seed("conv-1", "pdf", "application/pdf", "d.pdf", "Doc", fixturePDF(6))
	r := h.preview(rc.ID, 0, seam.ArtifactPreviewFull, nil)
	if !r.OK || r.PageCount != 6 || len(r.Pages) != 4 || r.Cached {
		t.Fatalf("full: %+v", r)
	}
	again := h.preview(rc.ID, 0, seam.ArtifactPreviewFull, nil)
	if !again.OK || !again.Cached || strings.Join(again.Pages, ",") != strings.Join(r.Pages, ",") {
		t.Fatalf("a repeat of the same request must come from the content-addressed cache: %+v", again)
	}
	if n := len(h.logs.find(slog.LevelDebug, "artifact preview cache hit")); n != 1 {
		t.Fatalf("cache hit logged %d times at DEBUG, want 1", n)
	}
	rest := h.preview(rc.ID, 0, seam.ArtifactPreviewFull, func(q *seam.ArtifactsPreviewRequest) { q.Page = 5 })
	if !rest.OK || rest.FirstPage != 5 || len(rest.Pages) != 2 || rest.Cached {
		t.Fatalf("pages 5-6 (the engine stops at the last page): %+v", rest)
	}
	past := h.preview(rc.ID, 0, seam.ArtifactPreviewFull, func(q *seam.ArtifactsPreviewRequest) { q.Page = 9 })
	if past.OK || past.Failure == nil || past.Failure.Code != "ERR-PREVIEW-PDF-PAGE" || past.Failure.Cause == "" {
		t.Fatalf("page past the end must be a typed failure with its cause: %+v", past)
	}
}

func TestArtifactsPreviewSpreadsheetWindowing(t *testing.T) {
	h := newArtifactHarness(t)
	rc := h.seed("conv-1", "spreadsheet", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "t.xlsx", "Book", fixtureXLSX(t))
	r := h.preview(rc.ID, 0, seam.ArtifactPreviewFull, func(q *seam.ArtifactsPreviewRequest) { q.RowOffset, q.RowLimit = 25, 10 })
	if !r.OK || r.RowOffset != 25 || len(r.Rows) != 5 || r.Rows[0][0] != "r26c1" || r.Truncated {
		t.Fatalf("window at row 25: offset=%d rows=%d truncated=%v", r.RowOffset, len(r.Rows), r.Truncated)
	}
	other := h.preview(rc.ID, 0, seam.ArtifactPreviewFull, func(q *seam.ArtifactsPreviewRequest) { q.Sheet = "Totals" })
	if !other.OK || other.Sheet != "Totals" || len(other.Rows) != 1 || other.Rows[0][0] != "sum" {
		t.Fatalf("second sheet: %+v", other)
	}
}

func TestArtifactsPreviewFailuresAreTypedWithTheirCause(t *testing.T) {
	h := newArtifactHarness(t)
	bad := h.seed("conv-1", "pdf", "application/pdf", "broken.pdf", "Broken", []byte("%PDF-1.4 truncated"))
	r := h.preview(bad.ID, 0, seam.ArtifactPreviewFull, nil)
	if r.OK || r.Failure == nil || r.Failure.Code != "ERR-PREVIEW-PDF-INVALID" || r.Failure.Message == "" || r.Failure.Cause == "" || r.Kind != seam.ArtifactPreviewPDF {
		t.Fatalf("corrupt pdf: %+v", r)
	}
	legacy := h.seed("conv-1", "document", "application/msword", "old.doc", "Old", []byte("\xd0\xcf\x11\xe0legacy"))
	if r := h.preview(legacy.ID, 0, seam.ArtifactPreviewFull, nil); r.OK || r.Failure == nil || r.Failure.Code != "ERR-PREVIEW-UNSUPPORTED" {
		t.Fatalf("legacy .doc: %+v", r)
	}
	sevenZip := h.seed("conv-1", "archive", "application/x-7z-compressed", "a.7z", "Seven", []byte("7z\xbc\xaf\x27\x1c0000"))
	if r := h.preview(sevenZip.ID, 0, seam.ArtifactPreviewFull, nil); r.OK || r.Failure == nil || r.Failure.Code != "ERR-PREVIEW-UNSUPPORTED" {
		t.Fatalf("7z: %+v", r)
	}
	if r := h.preview(strings.Repeat("a", 32), 0, seam.ArtifactPreviewFull, nil); r.OK || r.Failure.Code != "ERR-ARTIFACT-NOT-FOUND" {
		t.Fatalf("unknown artifact: %+v", r)
	}
	if r := h.preview(bad.ID, 7, seam.ArtifactPreviewFull, nil); r.OK || r.Failure.Code != "ERR-ARTIFACT-NOT-FOUND" {
		t.Fatalf("unknown version: %+v", r)
	}
	if r := h.preview(bad.ID, 0, "huge", nil); r.OK || r.Failure.Code != "ERR-ARTIFACT-INVALID" {
		t.Fatalf("bad mode: %+v", r)
	}
	text := h.seed("conv-1", "text", "text/plain", "gone.txt", "Gone", []byte("bytes about to vanish"))
	if err := os.Remove(filepath.Join(h.root, "objects", "sha256", text.Digest[:2], text.Digest[2:4], text.Digest)); err != nil {
		t.Fatal(err)
	}
	if r := h.preview(text.ID, 0, seam.ArtifactPreviewFull, nil); r.OK || r.Failure.Code != "ERR-ARTIFACT-OBJECT-MISSING" {
		t.Fatalf("missing object: %+v", r)
	}
}
