package conversation

import (
	"context"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLineKindReadsTheEnvelopeWithoutDecoding(t *testing.T) {
	for line, want := range map[string]string{
		`{"version":1,"entry_id":"e","kind":"message","conversation_id":"c"}`: "message",
		`{"version":1,"entry_id":"e","kind":"fact","fact":"root"}`:            "fact",
		`{"no":"kind here"}`:    "",
		`{"kind":"unterminated`: "",
	} {
		if got := lineKind([]byte(line)); got != want {
			t.Errorf("lineKind(%s) = %q, want %q", line, got, want)
		}
	}
}

func TestScanTranscriptLinesRefusesATornTailAndKeepsNothing(t *testing.T) {
	path := t.TempDir() + "/gen-x.jsonl"
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var seen []string
	read, err := scanTranscriptLines(path, "gen:x", func(_ int, line []byte) error { seen = append(seen, string(line)); return nil })
	if err != nil || read != 8 || len(seen) != 2 || seen[0] != "one" || seen[1] != "two" {
		t.Fatalf("scan = %v read=%d err=%v", seen, read, err)
	}
	if err = os.WriteFile(path, []byte("one\ntw"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = scanTranscriptLines(path, "gen:x", func(int, []byte) error { return nil }); err == nil {
		t.Fatal("a torn final line was scanned as a whole line")
	}
}

func TestWakeLookupAnswersAbsentSourceFromBytesWithoutParsing(t *testing.T) {
	root := t.TempDir()
	b := &corpusBuilder{id: "wake-prefilter"}
	b.start()
	b.turn(1)
	for _, line := range b.lines {
		if line.Kind == "message" && line.Role == "user" {
			line.Message.InboxItems[0].SourceRef = "teams:sender:delivery-1"
		}
	}
	writeCorpusFile(t, root, b.id, b.lines)
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{transcriptFiles: files}
	ctx := context.Background()
	logs := captureLog(t)

	wake, err := store.ReadTranscriptWake(ctx, seam.OpaqueID(b.id), "teams:sender:never-sent")
	if err != nil || wake != nil || files.loads.Load() != 0 {
		t.Fatalf("absent source: wake=%v err=%v loads=%d (want nil, nil, 0)", wake, err, files.loads.Load())
	}
	if got := logs.records("conversation historical transcript scan"); len(got) != 0 {
		t.Fatalf("absent source reached chunk decoder: %v", got)
	}
	wake, err = store.ReadTranscriptWake(ctx, seam.OpaqueID(b.id), "teams:sender:delivery-1")
	if err != nil || wake == nil || wake.OperationID != "op-1" || files.loads.Load() != 0 {
		t.Fatalf("present source: wake=%+v err=%v loads=%d (want op-1, no parse)", wake, err, files.loads.Load())
	}
	if got := logs.records("conversation historical transcript scan"); len(got) != 1 {
		t.Fatalf("present source should reach chunk decoder once, got %d receipts", len(got))
	}
	// Neither present nor absent lookups populate the parse cache.
	if wake, err = store.ReadTranscriptWake(ctx, seam.OpaqueID(b.id), "teams:sender:never-sent"); err != nil || wake != nil || files.loads.Load() != 0 {
		t.Fatalf("absent source after lookup: wake=%v err=%v loads=%d", wake, err, files.loads.Load())
	}
}

func TestHistoricalTranscriptIsReadOncePerArchivedFile(t *testing.T) {
	root := t.TempDir()
	b := &corpusBuilder{id: "hist-cache"}
	b.start()
	b.turn(1)
	writeCorpusFile(t, root, b.id, b.lines)
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = files.moveToArchive(b.id); err != nil {
		t.Fatal(err)
	}
	store := &Store{transcriptFiles: files}
	ctx := context.Background()
	logs := captureLog(t)
	parsedBytes := func() (n int) {
		for _, rec := range logs.records("conversation transcript parsed") {
			if rec["bytes"].(float64) > 0 {
				n++
			}
		}
		return n
	}
	first, err := store.LoadHistoricalTranscript(ctx, seam.OpaqueID(b.id))
	if err != nil || len(first.Entries) == 0 || parsedBytes() != 1 {
		t.Fatalf("first read: entries=%d err=%v archived parses=%d (want 1)", len(first.Entries), err, parsedBytes())
	}
	second, err := store.LoadHistoricalTranscript(ctx, seam.OpaqueID(b.id))
	if err != nil || len(second.Entries) != len(first.Entries) || parsedBytes() != 1 {
		t.Fatalf("second read: entries=%d err=%v archived parses=%d (want still 1)", len(second.Entries), err, parsedBytes())
	}
	// A restored (live) conversation is read live, never from the archive's copy.
	if _, ok := archivedKeyOf(files, "no-such-conversation"); ok {
		t.Fatal("a conversation with no archived file has an archived key")
	}
}
