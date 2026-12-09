package conversation

import (
	"os"
	"testing"
	"time"
)

// What this shows (gormlin_bugs:654): a goal wake's claim history comes from
// the kept transcript, without parsing the file again, and holds the same
// lines a strict read would; a torn tail still gets the strict read and its
// refusal, so absence is never claimed from an incomplete file.
func TestClaimHistoryReadsTheKeptTranscript(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	writeProfileTranscript(t, dir, 0, 30, start)
	files, err := NewTranscriptFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	id := profileConversationID(0)
	path, transcriptID, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	unlock := files.lockConv(id, "test")
	state, source, err := claimHistoryState(files, id, path, transcriptID)
	if err != nil || source != "kept" {
		t.Fatalf("first read: source %q, err %v; want kept", source, err)
	}
	strict, err := readTranscriptFile(path, id, transcriptID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.ordered) != len(strict.ordered) {
		t.Fatalf("kept state has %d lines, strict read %d", len(state.ordered), len(strict.ordered))
	}
	loads := files.loads.Load()
	if _, source, err = claimHistoryState(files, id, path, transcriptID); err != nil || source != "kept" || files.loads.Load() != loads {
		t.Fatalf("second read: source %q, err %v, parses %d -> %d; want kept with no parse", source, err, loads, files.loads.Load())
	}
	unlock()

	torn := profileConversationID(1)
	writeProfileTranscript(t, dir, 1, 3, start)
	tornPath, tornID, err := files.path(torn)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(tornPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(`{"version":1,"entry_id":"half`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	defer files.lockConv(torn, "test")()
	if _, source, err = claimHistoryState(files, torn, tornPath, tornID); err == nil || source != "strict_reread" {
		t.Fatalf("torn tail: source %q, err %v; want the strict read's refusal", source, err)
	}
}
