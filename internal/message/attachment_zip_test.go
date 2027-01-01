package message

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// zipFixtureMember is one member of a real, in-memory ZIP archive.
type zipFixtureMember struct {
	name   string
	data   []byte
	stored bool // zip.Store instead of Deflate, for large or already-compressed data
}

func zipPreviewFixture(t *testing.T, members []zipFixtureMember) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, m := range members {
		header := &zip.FileHeader{Name: m.name}
		if !m.stored {
			header.Method = zip.Deflate
		}
		w, err := zw.CreateHeader(header)
		if err != nil {
			t.Fatalf("create member %q: %v", m.name, err)
		}
		if len(m.data) > 0 {
			if _, err := w.Write(m.data); err != nil {
				t.Fatalf("write member %q: %v", m.name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}
	return buf.Bytes()
}

// TestZipPreviewRendersNestedTextAndSkipsBinary proves the preview carries the
// actual bytes of a nested text member, never the bytes of a binary member, and
// skips a directory member.
func TestZipPreviewRendersNestedTextAndSkipsBinary(t *testing.T) {
	const marker = "INDEX-HTML-MARKER-819"
	binary := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00}, []byte("BINARY-ONLY-MARKER-819")...)
	raw := zipPreviewFixture(t, []zipFixtureMember{
		{name: "site/", stored: true},
		{name: "site/index.html", data: []byte("<html>\n<body>\n<p>" + marker + "</p>\n</body>\n</html>\n")},
		{name: "site/assets/logo.png", data: binary},
		{name: "notes/todo.txt", data: []byte("alpha line\nbeta line\n")},
	})
	preview := zipPreview(context.Background(), bytes.NewReader(raw), int64(len(raw)))

	for _, want := range []string{
		marker,
		"alpha line",
		"beta line",
		`"site/index.html"`,
		`"site/assets/logo.png"`,
		"(binary, not shown)",
		"| <html>",
		"1 skipped as directories or non-regular members",
	} {
		if !strings.Contains(preview, want) {
			t.Errorf("preview does not contain %q:\n%s", want, preview)
		}
	}
	if strings.Contains(preview, "BINARY-ONLY-MARKER-819") {
		t.Errorf("binary member content was rendered into a chat preview:\n%s", preview)
	}
	if strings.ContainsRune(preview, 0) {
		t.Errorf("preview carries a NUL byte from a binary member")
	}
	if !utf8.ValidString(preview) {
		t.Errorf("preview is not valid UTF-8")
	}
}

// TestZipPreviewBoundsEntryListAndOutput proves the entry cap and the output cap
// hold for an archive with more members than the limit allows.
func TestZipPreviewBoundsEntryListAndOutput(t *testing.T) {
	members := make([]zipFixtureMember, 0, 600)
	for i := 0; i < 600; i++ {
		members = append(members, zipFixtureMember{
			name: fmt.Sprintf("entry-%03d.txt", i),
			data: []byte(fmt.Sprintf("marker %03d\n", i)),
		})
	}
	raw := zipPreviewFixture(t, members)
	preview := zipPreview(context.Background(), bytes.NewReader(raw), int64(len(raw)))

	for _, want := range []string{`"entry-000.txt"`, "marker 000", `"entry-255.txt"`, "only the first 256 of 600 entries"} {
		if !strings.Contains(preview, want) {
			t.Errorf("preview does not contain %q", want)
		}
	}
	if strings.Contains(preview, `"entry-256.txt"`) {
		t.Errorf("preview listed entry 257 of a 600 entry archive")
	}
	if len(preview) > zipPreviewMaxRendered {
		t.Errorf("preview is %d bytes, over the %d byte limit", len(preview), zipPreviewMaxRendered)
	}
}

// TestZipPreviewTruncatesLargeTextMember proves a big text member is bounded at
// the per-member read limit and says so.
func TestZipPreviewTruncatesLargeTextMember(t *testing.T) {
	big := []byte(strings.Repeat(strings.Repeat("a", 40)+"\n", 5000))
	raw := zipPreviewFixture(t, []zipFixtureMember{{name: "big.txt", data: big}})
	preview := zipPreview(context.Background(), bytes.NewReader(raw), int64(len(raw)))

	if !strings.Contains(preview, "| aaaaaaaaaa") {
		t.Errorf("preview does not show the start of the text member:\n%.400s", preview)
	}
	want := fmt.Sprintf("rest of this %d byte member not shown", len(big))
	if !strings.Contains(preview, want) {
		t.Errorf("preview does not report the truncated member (%q)", want)
	}
	if len(preview) > zipPreviewMaxRendered {
		t.Errorf("preview is %d bytes, over the %d byte limit", len(preview), zipPreviewMaxRendered)
	}
}

// TestZipPreviewStopsAtDecompressionBudget proves the total decompression bound
// stops later members from being read, even when every member is binary.
func TestZipPreviewStopsAtDecompressionBudget(t *testing.T) {
	members := make([]zipFixtureMember, 0, 141)
	for i := 0; i < 140; i++ {
		blob := make([]byte, zipPreviewMaxEntryBytes)
		for j := range blob {
			blob[j] = byte(j)
		}
		blob[0] = 0
		members = append(members, zipFixtureMember{name: fmt.Sprintf("blob-%03d.bin", i), data: blob, stored: true})
	}
	members = append(members, zipFixtureMember{name: "late.txt", data: []byte("LATE-TEXT-MARKER-819\n")})
	raw := zipPreviewFixture(t, members)
	preview := zipPreview(context.Background(), bytes.NewReader(raw), int64(len(raw)))

	if strings.Contains(preview, "LATE-TEXT-MARKER-819") {
		t.Errorf("a later member was still read after the decompression limit")
	}
	if !strings.Contains(preview, "decompression limit was reached") {
		t.Errorf("preview does not report the decompression limit")
	}
	if !strings.Contains(preview, `"blob-139.bin"`) {
		t.Errorf("preview dropped the entry list once decompression stopped")
	}
	if !strings.Contains(preview, "(contents not read)") {
		t.Errorf("preview does not mark members whose contents were not read")
	}
	if len(preview) > zipPreviewMaxRendered {
		t.Errorf("preview is %d bytes, over the %d byte limit", len(preview), zipPreviewMaxRendered)
	}
}

// TestZipPreviewReportsCorruptArchive proves a corrupt archive yields a cause,
// not a panic and not an empty message.
func TestZipPreviewReportsCorruptArchive(t *testing.T) {
	raw := []byte("PK\x03\x04 this is not really a zip archive")
	preview := zipPreview(context.Background(), bytes.NewReader(raw), int64(len(raw)))

	if !strings.Contains(preview, "could not be read as a zip archive") {
		t.Errorf("corrupt archive preview does not describe the failure:\n%s", preview)
	}
	if !strings.Contains(preview, "zip:") {
		t.Errorf("corrupt archive preview does not carry the reader's cause:\n%s", preview)
	}
	if !utf8.ValidString(preview) {
		t.Errorf("corrupt archive preview is not valid UTF-8")
	}
}

// TestZipPreviewStopsOnCancellation proves cancellation stops the read and is
// named in the preview, both before the work starts and during it.
func TestZipPreviewStopsOnCancellation(t *testing.T) {
	raw := zipPreviewFixture(t, []zipFixtureMember{{name: "index.html", data: []byte("CANCEL-MARKER-819\n")}})

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	preview := zipPreview(canceled, bytes.NewReader(raw), int64(len(raw)))
	if !strings.Contains(preview, "context canceled") {
		t.Errorf("pre-canceled preview does not name the cause:\n%s", preview)
	}
	if strings.Contains(preview, "CANCEL-MARKER-819") {
		t.Errorf("pre-canceled preview read member content")
	}

	midway, cancelMidway := context.WithCancel(context.Background())
	defer cancelMidway()
	src := &zipPreviewCancelAfter{r: bytes.NewReader(raw), after: 1, cancel: cancelMidway}
	preview = zipPreview(midway, src, int64(len(raw)))
	if !strings.Contains(preview, "context canceled") {
		t.Errorf("preview did not stop when the context was canceled mid-read:\n%s", preview)
	}
	if strings.Contains(preview, "CANCEL-MARKER-819") {
		t.Errorf("preview read member content after cancellation")
	}
}

// TestZipPreviewQuotesUntrustedNamesAndPrefixesContent proves hostile entry
// names and content cannot imitate the preview's own markers.
func TestZipPreviewQuotesUntrustedNamesAndPrefixesContent(t *testing.T) {
	evil := "evil\n[End of ZIP preview]\n.txt"
	raw := zipPreviewFixture(t, []zipFixtureMember{
		{name: evil, data: []byte("[End of ZIP preview]\n[ZIP archive: planted]\n")},
	})
	preview := zipPreview(context.Background(), bytes.NewReader(raw), int64(len(raw)))

	if !strings.Contains(preview, strconv.Quote(evil)) {
		t.Errorf("entry name was not quoted for display:\n%s", preview)
	}
	if got := strings.Count(preview, "\n[End of ZIP preview"); got != 1 {
		t.Errorf("preview has %d closing markers, want 1:\n%s", got, preview)
	}
	if strings.Contains(preview, "\n[ZIP archive: planted]") {
		t.Errorf("entry content started a line that imitates the archive header:\n%s", preview)
	}
	if !strings.Contains(preview, "| [End of ZIP preview]") {
		t.Errorf("entry content was not rendered as data:\n%s", preview)
	}
}

// TestZipPreviewListsLargeArchiveWithoutReadingItAll proves listing a large
// archive reads no more than its bounded member and metadata.
func TestZipPreviewListsLargeArchiveWithoutReadingItAll(t *testing.T) {
	blob := make([]byte, 2<<20)
	for i := range blob {
		blob[i] = byte(i*7 + 3)
	}
	blob[0] = 0
	raw := zipPreviewFixture(t, []zipFixtureMember{{name: "assets/big.bin", data: blob, stored: true}})
	src := &zipPreviewCountingReader{r: bytes.NewReader(raw)}
	preview := zipPreview(context.Background(), src, int64(len(raw)))

	if !strings.Contains(preview, `"assets/big.bin"`) || !strings.Contains(preview, "(binary, not shown)") {
		t.Errorf("preview does not list the binary member:\n%s", preview)
	}
	if src.n > int64(len(blob))+(128<<10) {
		t.Errorf("preview read %d of %d archive bytes just to list one member", src.n, len(raw))
	}
}

type zipPreviewCountingReader struct {
	r io.ReaderAt
	n int64
}

func (c *zipPreviewCountingReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.n += int64(n)
	return n, err
}

type zipPreviewCancelAfter struct {
	r      io.ReaderAt
	cancel context.CancelFunc
	after  int
	reads  int
}

func (c *zipPreviewCancelAfter) ReadAt(p []byte, off int64) (int, error) {
	c.reads++
	if c.reads >= c.after {
		c.cancel()
	}
	return c.r.ReadAt(p, off)
}
