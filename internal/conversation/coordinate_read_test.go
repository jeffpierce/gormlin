package conversation

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// coldFiles is a transcript view over root in a fresh process: no summary is
// held in memory and no transcript is parsed.
func coldFiles(t *testing.T, root string) *TranscriptFiles {
	t.Helper()
	summaryBooks.Delete(summaryBookKey(root))
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func readSavedSummary(t *testing.T, files *TranscriptFiles, id string) map[string]json.RawMessage {
	t.Helper()
	path, err := files.summaryPath(id)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCoordinateOfAColdTranscriptIsReadFromItsSummaryNotParsed(t *testing.T) {
	root := t.TempDir()
	ids := summaryFixture(t, root)
	ctx := context.Background()
	cold := coldFiles(t, root)
	for _, id := range ids {
		head, generation, owner, err := loadCoordinateFrom(ctx, cold, id)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if head == "" || generation != 0 || owner != "agent" {
			t.Fatalf("%s: coordinate %q %d %q", id, head, generation, owner)
		}
	}
	if loads := cold.loads.Load(); loads != 0 {
		t.Fatalf("reading the coordinates of %d cold transcripts parsed %d of them", len(ids), loads)
	}
	if head, _, _, _ := loadCoordinateFrom(ctx, cold, "sum-a"); head != "sum-a-h0" {
		t.Fatalf("head from the summary is %q", head)
	}
}

func TestCoordinateFromSummaryEqualsCoordinateFromParse(t *testing.T) {
	root := t.TempDir()
	ids := summaryFixture(t, root)
	ctx := context.Background()
	fromSummary := coldFiles(t, root)
	for _, id := range ids {
		wantHead, wantGeneration, wantOwner, wantErr := loadCoordinateParsedForTest(ctx, coldFiles(t, root), id)
		head, generation, owner, err := loadCoordinateFrom(ctx, fromSummary, id)
		if errText(err) != errText(wantErr) || head != wantHead || generation != wantGeneration || owner != wantOwner {
			t.Fatalf("%s: summary says %q %d %q (%v), the parse says %q %d %q (%v)", id, head, generation, owner, err, wantHead, wantGeneration, wantOwner, wantErr)
		}
	}
}

// loadCoordinateParsedForTest is the coordinate read as it was before the
// summary could answer it: the head fact and the root fact from the parse.
func loadCoordinateParsedForTest(ctx context.Context, files *TranscriptFiles, id string) (string, int64, string, error) {
	head, err := transcriptHead(ctx, files, id)
	if err != nil {
		return "", 0, "", err
	}
	var root ConversationRoot
	if _, err := files.ReadFact(ctx, id, factRoot, &root); err != nil {
		return "", 0, "", err
	}
	return head.HeadID, head.Generation, root.StandingAgentID, nil
}

func TestCoordinateParsesWhenTheSummaryHasNoOwnerAndSavesOneThatHasIt(t *testing.T) {
	root := t.TempDir()
	summaryFixture(t, root)
	ctx := context.Background()
	files := coldFiles(t, root)
	// A summary saved before Owner existed: the same file without that field.
	saved := readSavedSummary(t, files, "sum-a")
	if _, ok := saved["owner"]; !ok {
		t.Fatalf("a freshly written summary lacks owner: %v", saved)
	}
	delete(saved, "owner")
	raw, _ := json.Marshal(saved)
	path, _ := files.summaryPath("sum-a")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	old := coldFiles(t, root)
	head, _, owner, err := loadCoordinateFrom(ctx, old, "sum-a")
	if err != nil || head != "sum-a-h0" || owner != "agent" {
		t.Fatalf("coordinate of a summary with no owner: %q %q %v", head, owner, err)
	}
	if loads := old.loads.Load(); loads != 1 {
		t.Fatalf("a summary with no owner should be answered by one parse, got %d", loads)
	}
	if _, ok := readSavedSummary(t, old, "sum-a")["owner"]; !ok {
		t.Fatal("the parse did not save a summary that states the owner")
	}
	next := coldFiles(t, root)
	if _, _, _, err := loadCoordinateFrom(ctx, next, "sum-a"); err != nil || next.loads.Load() != 0 {
		t.Fatalf("after the summary was saved with its owner the coordinate still parsed: loads=%d err=%v", next.loads.Load(), err)
	}
	// The open transcript answers from itself, not from a summary.
	if _, _, _, err := loadCoordinateFrom(ctx, old, "sum-a"); err != nil || old.loads.Load() != 1 {
		t.Fatalf("a transcript this process holds was parsed again: loads=%d err=%v", old.loads.Load(), err)
	}
}

func TestCoordinateParsesWhenTheTranscriptChangedUnderItsSummary(t *testing.T) {
	root := t.TempDir()
	summaryFixture(t, root)
	ctx := context.Background()
	files := coldFiles(t, root)
	path, _, err := files.path("sum-b")
	if err != nil {
		t.Fatal(err)
	}
	// Another writer appends a line; the saved summary no longer describes the file.
	transcriptID, _ := TranscriptID("sum-b")
	raw, _ := json.Marshal(transcriptFileLine{Version: transcriptFileVersion, EntryID: "late-fact", Kind: factKinds, ConversationID: "sum-b",
		TranscriptID: transcriptID, Fact: "native_session", Value: json.RawMessage(`{"x":1}`)})
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		t.Fatal(err)
	}
	f.Close()
	cold := coldFiles(t, root)
	head, _, owner, err := loadCoordinateFrom(ctx, cold, "sum-b")
	if err != nil || head != "sum-b-h0" || owner != "agent" {
		t.Fatalf("coordinate after an outside append: %q %q %v", head, owner, err)
	}
	if cold.loads.Load() != 1 {
		t.Fatalf("a summary that does not describe the file must not answer: loads=%d", cold.loads.Load())
	}
}

func TestCoordinateOfAMissingTranscriptIsNotFound(t *testing.T) {
	files := coldFiles(t, t.TempDir())
	_, _, _, err := loadCoordinateFrom(context.Background(), files, "nobody")
	var missing *NotFoundError
	if !errors.As(err, &missing) {
		t.Fatalf("missing transcript: %v", err)
	}
}

func checkColdCoordinate(t *testing.T, dir, id string) (firstMS, secondMS int64) {
	t.Helper()
	ctx := context.Background()
	first := coldFiles(t, dir)
	started := time.Now()
	head, generation, owner, err := loadCoordinateFrom(ctx, first, id)
	if err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	firstMS = time.Since(started).Milliseconds()
	second := coldFiles(t, dir)
	started = time.Now()
	head2, generation2, owner2, err := loadCoordinateFrom(ctx, second, id)
	secondMS = time.Since(started).Milliseconds()
	if err != nil || head2 != head || generation2 != generation || owner2 != owner {
		t.Fatalf("%s: second read %q %d %q (%v), first read %q %d %q", id, head2, generation2, owner2, err, head, generation, owner)
	}
	if loads := second.loads.Load(); loads != 0 {
		t.Fatalf("%s: the coordinate of a cold transcript with a saved summary parsed it (%d loads)", id, loads)
	}
	return firstMS, secondMS
}

func TestCoordinateOfALargeColdTranscriptDoesNotParseOnceItsSummaryIsSaved(t *testing.T) {
	dir := t.TempDir()
	size := writeProfileTranscript(t, dir, 0, 120, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	first, second := checkColdCoordinate(t, dir, profileConversationID(0))
	t.Logf("%.1f MB transcript: first coordinate read %d ms (parse), second %d ms (summary)", float64(size)/(1<<20), first, second)
}

// TestCoordinateOfRealTranscriptCopies is the same over the copies named by
// GORMLIN_FOLD_EQUIV_DIR; summaries are saved beside the copies.
func TestCoordinateOfRealTranscriptCopies(t *testing.T) {
	dir := os.Getenv("GORMLIN_FOLD_EQUIV_DIR")
	if dir == "" {
		t.Skip("set GORMLIN_FOLD_EQUIV_DIR to a folder holding copies of real transcripts")
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "gen-*.jsonl"))
	for _, path := range paths {
		raw, err := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "gen-"), ".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		info, _ := os.Stat(path)
		first, second := checkColdCoordinate(t, dir, string(raw))
		t.Logf("%s (%.1f MB): first coordinate read %d ms (parse), second %d ms (summary, no parse)", filepath.Base(path)[:16], float64(info.Size())/(1<<20), first, second)
	}
}

// Listing and resuming a saved tab reads its coordinate and nothing else of the
// transcript: after a restart (no transcript open, no summary in memory) the
// resume of a conversation does not parse its file.
func TestResumeOfAColdConversationParsesNothing(t *testing.T) {
	s, from, _ := rehomeFixture(t)
	files := s.transcriptFiles
	refreshTranscriptFiles(files)
	summaryBooks.Delete(summaryBookKey(files.root))
	logs := captureLog(t)
	mutation, err := s.ResumeConversation(context.Background(), seam.ResumeConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: seam.SurfaceEndpoint{}}, ConversationID: from.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	if mutation.Conversation.ConversationID != from.ConversationID || mutation.Conversation.HeadID != from.HeadID || mutation.Conversation.StandingAgentID != from.StandingAgentID {
		t.Fatalf("resumed %+v, saved %+v", mutation.Conversation, from)
	}
	// Resuming may create the standing main conversation (a new, empty file);
	// the resumed conversation itself is not parsed.
	for _, rec := range logs.records("conversation transcript parsed") {
		if rec["conversation_id"] == string(from.ConversationID) {
			t.Fatalf("resuming a cold conversation parsed it: %v", rec)
		}
	}
}
