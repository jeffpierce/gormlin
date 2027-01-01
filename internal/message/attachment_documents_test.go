package message

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/provider/ollama"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Operator file attachments (bug 819). The bytes an operator picked are kept once,
// in the object store, and the canonical transcript keeps only that reference. A
// route with native file input gets the same bytes as base64; a route without it
// gets a note naming the stored file and the fs.read path that returns it. A ZIP
// is never a native provider file, so its own readable text must be in the request.

const (
	attachDocsZipMediaType         = "application/zip"
	attachDocsBinaryMediaType      = "application/octet-stream"
	attachDocsTextMediaType        = "text/markdown"
	attachDocsPDFMediaType         = "application/pdf"
	attachDocsSpreadsheetMediaType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	attachDocsZipRenderLimit       = 256<<10 + 4096
)

// attachDocsFile is one operator attachment in a real object store: the exact
// bytes, the reference they resolve to, and the canonical document block.
type attachDocsFile struct {
	name      string
	mediaType string
	data      []byte
	ref       objects.Ref
	block     seam.ContentBlock
}

func attachDocsPut(t *testing.T, store objects.Store, name, mediaType string, data []byte) attachDocsFile {
	t.Helper()
	ref, err := store.Put(context.Background(), data, mediaType)
	if err != nil {
		t.Fatalf("store %s: %v", name, err)
	}
	return attachDocsFile{name: name, mediaType: mediaType, data: data, ref: ref, block: seam.ContentBlock{
		Type: seam.ContentBlockDocument, URI: store.URI(ref), Filename: name, MediaType: mediaType, Size: ref.Size}}
}

// attachDocsBinary is deterministic bytes no text path may copy verbatim: not
// valid UTF-8, starting with a NUL.
func attachDocsBinary(n int) []byte {
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(i*7 + 3)
	}
	data[0], data[1], data[2] = 0x00, 0xff, 0xfe
	return data
}

// attachDocsZip is a real ZIP: a nested HTML page carrying marker, UTF-8 text
// and binary entries, and a large valid-UTF-8 entry the preview must not render.
func attachDocsZip(t *testing.T, marker string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, entry := range []struct {
		name string
		data []byte
	}{
		{"site/pages/index.html", []byte("<html><body><h1>" + marker + "</h1></body></html>")},
		{"notes/readme.txt", []byte("zip plain text entry\n")},
		{"assets/payload.bin", attachDocsBinary(32)},
		{"media/big.txt", bytes.Repeat([]byte("A"), 1<<20)},
	} {
		file, err := w.Create(entry.name)
		if err != nil {
			t.Fatalf("zip create %s: %v", entry.name, err)
		}
		if _, err := file.Write(entry.data); err != nil {
			t.Fatalf("zip write %s: %v", entry.name, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

// attachDocsResponsesRoute is the OpenAI Responses route as the message package
// sees it: native file input for documents, spreadsheets and PDF, never for a
// ZIP or unknown binary. The embedded adapter backs the rest of the interface.
type attachDocsResponsesRoute struct{ *anthropic.Adapter }

func (*attachDocsResponsesRoute) SupportsPDFInput() bool { return true }

func (*attachDocsResponsesRoute) SupportsFileInputFor(_ seam.DispatchRequest, b seam.ContentBlock) bool {
	switch b.MediaType {
	case attachDocsPDFMediaType, attachDocsSpreadsheetMediaType,
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return true
	}
	return false
}

func attachDocsAuthority(t *testing.T, store objects.Store) *Authority {
	t.Helper()
	authority := New(Config{Store: newFakeStore(), Classifier: fakeClassifier{}, ImageObjects: store,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Cleanup(authority.Close)
	return authority
}

// attachDocsRequireNative checks a document block on the request body: the
// canonical document reference is intact and the bytes are the operator's.
func attachDocsRequireNative(t *testing.T, block seam.ContentBlock, file attachDocsFile) {
	t.Helper()
	if block.Type != seam.ContentBlockDocument || block.URI != file.block.URI || block.Filename != file.name ||
		block.MediaType != file.mediaType || block.Size != file.block.Size {
		t.Fatalf("%s: native block must keep its canonical document reference: %+v", file.name, block)
	}
	var payload struct {
		Encoding string `json:"encoding"`
		Data     string `json:"data"`
	}
	if err := json.Unmarshal(block.Data, &payload); err != nil || payload.Encoding != "base64" {
		t.Fatalf("%s: native document is not base64 JSON: %v (%s)", file.name, err, block.Data)
	}
	decoded, err := base64.StdEncoding.DecodeString(payload.Data)
	if err != nil || !bytes.Equal(decoded, file.data) {
		t.Fatalf("%s: native bytes differ: %v (got %d, want %d)", file.name, err, len(decoded), len(file.data))
	}
}

func attachDocsRequireText(t *testing.T, block seam.ContentBlock, file attachDocsFile, contents string) {
	t.Helper()
	if block.Type != seam.ContentBlockText || !strings.Contains(block.Text, contents) || !strings.Contains(block.Text, file.name) {
		t.Fatalf("%s: a UTF-8 file must stay readable text (block %q):\n%s", file.name, block.Type, block.Text)
	}
}

// attachDocsSet is one chat's attachments in a real temporary object store.
type attachDocsSet struct {
	store                         objects.Store
	marker                        string
	zip, sheet, binary, text, pdf attachDocsFile
}

func attachDocsFixtures(t *testing.T, marker string) attachDocsSet {
	t.Helper()
	store := objects.Store{Root: t.TempDir()}
	prefix := strings.Repeat("a", 80) // Only the suffix distinguishes these files beyond the log abbreviation.
	return attachDocsSet{store: store, marker: marker,
		zip:    attachDocsPut(t, store, prefix+"-site.zip", attachDocsZipMediaType, attachDocsZip(t, marker)),
		sheet:  attachDocsPut(t, store, "plan.xlsx", attachDocsSpreadsheetMediaType, []byte("\x50\x4b\x03\x04plan\x00\xff\x01")),
		binary: attachDocsPut(t, store, "payload.bin", attachDocsBinaryMediaType, attachDocsBinary(64)),
		text:   attachDocsPut(t, store, prefix+"-notes.md", attachDocsTextMediaType, []byte("# Notes\nPLAIN-TEXT-MARKER-819\n")),
		pdf:    attachDocsPut(t, store, "brief.pdf", attachDocsPDFMediaType, []byte("%PDF-1.7\nTRAILER 819\n"))}
}

func (s attachDocsSet) requireStored(t *testing.T) {
	t.Helper()
	for _, file := range []attachDocsFile{s.zip, s.sheet, s.binary, s.text, s.pdf} {
		stored, err := s.store.Read(context.Background(), file.ref)
		if err != nil || !bytes.Equal(stored, file.data) {
			t.Fatalf("%s: stored bytes changed or unreadable: %v (%d want %d)", file.name, err, len(stored), len(file.data))
		}
	}
}

// requireNote checks a file delivered by local tools: named, sized,
// path-addressed, readable by fs.read, and never pasted as binary. The wants
// are extra strings the note must show, such as a ZIP's marker and entries.
func (s attachDocsSet) requireNote(t *testing.T, block seam.ContentBlock, file attachDocsFile, wants ...string) {
	t.Helper()
	if block.Type != seam.ContentBlockText || len(block.Data) != 0 {
		t.Fatalf("%s: route without native input sent block %q (data=%s), want a text note", file.name, block.Type, block.Data)
	}
	text := block.Text
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) || bytes.Contains([]byte(text), file.data) {
		t.Fatalf("%s: local note is not clean UTF-8 text: %q", file.name, text)
	}
	path, err := s.store.Path(file.ref)
	if err != nil {
		t.Fatalf("%s: object path: %v", file.name, err)
	}
	if !strings.Contains(text, path) && !strings.Contains(text, filepath.ToSlash(path)) {
		t.Fatalf("%s: local note missing object path %q: %s", file.name, path, text)
	}
	wants = append(wants, file.name, "attachment:"+file.ref.Digest, strconv.FormatInt(file.ref.Size, 10))
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("%s: local note is missing %q:\n%s", file.name, want, text)
		}
	}
	if lower := strings.ToLower(text); !strings.Contains(lower, "local") || !strings.Contains(lower, "base64") {
		t.Fatalf("%s: local note never says it is local and read as base64:\n%s", file.name, text)
	}
	if len(text) > attachDocsZipRenderLimit {
		t.Fatalf("%s: note is %d bytes, past the %d byte bounded preview budget", file.name, len(text), attachDocsZipRenderLimit)
	}
}

// The native route gets the operator's exact bytes for a spreadsheet and a PDF,
// and a note for what it cannot take natively; the canonical transcript and the
// stored objects are unchanged in both cases.
func TestAttachmentDocumentsReachResponsesNatively(t *testing.T) {
	files := attachDocsFixtures(t, "attach-819-html-marker-9b2e")
	prose := seam.ContentBlock{Type: seam.ContentBlockText, Text: "Please read these files."}
	blocks := []seam.ContentBlock{prose, files.sheet.block, files.zip.block, files.binary.block, files.text.block, files.pdf.block}
	adapter := &attachDocsResponsesRoute{Adapter: &anthropic.Adapter{}}
	if err := admitAttachmentDocuments(seam.Content{Blocks: blocks}, adapter); err != nil {
		t.Fatalf("a route with native file input must admit every file type: %v", err)
	}

	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.Content{Blocks: blocks}}}
	canonical := append([]seam.ContentBlock(nil), blocks...)
	got, err := attachDocsAuthority(t, files.store).materializeAttachmentDocuments(context.Background(), adapter, req, 0, 0)
	if err != nil {
		t.Fatalf("materialize for a native route: %v", err)
	}
	if !reflect.DeepEqual(req.Command.Input.Blocks, canonical) {
		t.Fatal("materializing a request changed the canonical transcript blocks")
	}
	if len(got.Command.Input.Blocks) != len(canonical) || !reflect.DeepEqual(got.Command.Input.Blocks[0], prose) {
		t.Fatalf("materialized %d blocks from %d: the order and the message text must be preserved",
			len(got.Command.Input.Blocks), len(canonical))
	}
	attachDocsRequireNative(t, got.Command.Input.Blocks[1], files.sheet)
	attachDocsRequireNative(t, got.Command.Input.Blocks[5], files.pdf)
	files.requireNote(t, got.Command.Input.Blocks[2], files.zip, files.marker, "index.html", "readme.txt")
	files.requireNote(t, got.Command.Input.Blocks[3], files.binary)
	attachDocsRequireText(t, got.Command.Input.Blocks[4], files.text, "PLAIN-TEXT-MARKER-819")
	files.requireStored(t)
}

// A route with no native file input still admits the files: they travel as a
// local, tool-readable location with descriptive text, never as binary in chat
// text and never as a provider field the route does not accept.
func TestAttachmentDocumentsReplayOnRouteWithoutFileInput(t *testing.T) {
	files := attachDocsFixtures(t, "attach-819-replay-marker-c17d")
	adapter := &ollama.Adapter{}
	blocks := []seam.ContentBlock{files.sheet.block, files.zip.block, files.binary.block, files.text.block}
	if err := admitAttachmentDocuments(seam.Content{Blocks: blocks}, adapter); err != nil {
		t.Fatalf("a route without native file input must admit files it can deliver locally: %v", err)
	}
	history := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "An earlier turn."}, files.pdf.block}}
	req := seam.DispatchRequest{
		Command: seam.SendCommand{Input: seam.Content{Blocks: blocks}},
		History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: history}}},
	}
	canonicalInput := append([]seam.ContentBlock(nil), blocks...)
	canonicalHistory := append([]seam.ContentBlock(nil), history.Blocks...)

	got, err := attachDocsAuthority(t, files.store).materializeAttachmentDocuments(context.Background(), adapter, req, 0, 0)
	if err != nil {
		t.Fatalf("materialize for a route without file input: %v", err)
	}
	if !reflect.DeepEqual(req.Command.Input.Blocks, canonicalInput) || !reflect.DeepEqual(req.History.Entries[0].Input.Blocks, canonicalHistory) {
		t.Fatal("materializing a replay changed the canonical transcript blocks")
	}
	if len(got.Command.Input.Blocks) != len(canonicalInput) || len(got.History.Entries[0].Input.Blocks) != len(canonicalHistory) {
		t.Fatal("replay must keep one block per attachment in place")
	}
	files.requireNote(t, got.Command.Input.Blocks[0], files.sheet)
	files.requireNote(t, got.Command.Input.Blocks[1], files.zip, files.marker, "index.html")
	files.requireNote(t, got.Command.Input.Blocks[2], files.binary)
	attachDocsRequireText(t, got.Command.Input.Blocks[3], files.text, "PLAIN-TEXT-MARKER-819")

	replayed := got.History.Entries[0].Input.Blocks[1]
	if replayed.Type != seam.ContentBlockText || len(replayed.Data) != 0 ||
		!strings.Contains(replayed.Text, files.pdf.name) || !strings.Contains(replayed.Text, strconv.FormatInt(files.pdf.ref.Size, 10)) {
		t.Fatalf("an earlier PDF on a route without native PDF input must stay a note: %+v\n%s", replayed, replayed.Text)
	}
	files.requireStored(t)
}

// Admission names a broken attachment instead of reading it: inline bytes in a
// canonical document block are refused by reason, before any provider attempt.
func TestAdmitAttachmentDocumentsRefusesInlineData(t *testing.T) {
	files := attachDocsFixtures(t, "attach-819-admit-marker")
	inline := files.zip.block
	inline.Data = json.RawMessage(`{"encoding":"base64","data":"AAEC"}`)
	err := admitAttachmentDocuments(seam.Content{Blocks: []seam.ContentBlock{inline}}, &attachDocsResponsesRoute{Adapter: &anthropic.Adapter{}})
	var refusal *imageRefusal
	if !errors.As(err, &refusal) || refusal.reason != reasonAttachmentInvalid {
		t.Fatalf("inline attachment data must be refused as %s, got %v", reasonAttachmentInvalid, err)
	}
}
