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

// loadCoordinateParsedForTest is the coordinate read as it was before the
// summary could answer it: the head fact and the root fact from the parse.
func loadCoordinateParsedForTest(ctx context.Context, files *TranscriptFiles, id string) (string, int64, string, error) {
	var head Head
	found, err := files.ReadFact(ctx, id, factHead, &head)
	if !found && err == nil {
		err = &NotFoundError{ConversationID: id}
	}
	if err != nil {
		return "", 0, "", err
	}
	var root ConversationRoot
	if _, err := files.ReadFact(ctx, id, factRoot, &root); err != nil {
		return "", 0, "", err
	}
	return head.HeadID, head.Generation, root.StandingAgentID, nil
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
		t.Fatalf("%s: the coordinate of a cold transcript with a held coordinate parsed it (%d loads)", id, loads)
	}
	return firstMS, secondMS
}

// transcriptPath is the active transcript file of id under root.
func transcriptPath(t *testing.T, root, id string) string {
	t.Helper()
	transcriptID, err := TranscriptID(id)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, "gen-"+strings.TrimPrefix(transcriptID, "gen:")+".jsonl")
}

// largeAssistantLine writes an assistant body of size bytes, the way a turn whose answer is long
// leaves one at the end of the file.
func largeAssistantLine(t *testing.T, b *corpusBuilder, gen int64, operation, messageID string, size int) {
	t.Helper()
	content, err := json.Marshal(seam.Content{Blocks: []seam.ContentBlock{{Type: "text", Text: strings.Repeat("x", size)}}})
	if err != nil {
		t.Fatal(err)
	}
	message := &TranscriptFileMessage{MessageID: messageID, ConversationID: b.id, Generation: gen, Role: "assistant",
		OperationID: operation, CreatedAt: corpusEpoch, Content: content}
	b.put(transcriptFileLine{EntryID: "big-" + operation, Kind: "message", OperationID: operation, Role: "assistant",
		ConversationGeneration: gen, Message: message})
}

// TestCoordinateOfACompressedArchiveIsReadWithoutAParse: an archived conversation's coordinate is
// read from the archive itself, once, and no read window is parsed or cached for it; a second read
// in the process answers from the coordinate the first one kept.
func TestCoordinateOfACompressedArchiveIsReadWithoutAParse(t *testing.T) {
	root := t.TempDir()
	b := &corpusBuilder{id: "archived-chat"}
	b.start()
	b.turn(1)
	for i := 0; i < 240; i++ {
		b.fact("padding", strings.Repeat("a", 8<<10))
	}
	b.turn(2)
	writeCorpusFile(t, root, b.id, b.lines)
	info, err := os.Stat(transcriptPath(t, root, b.id))
	if err != nil {
		t.Fatal(err)
	}
	files, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := files.moveToArchive(b.id); err != nil {
		t.Fatal(err)
	}
	buf := captureLog(t)
	ctx := context.Background()
	view, err := files.archiveView()
	if err != nil {
		t.Fatal(err)
	}
	head, generation, owner, err := loadCoordinateFrom(ctx, view, b.id)
	if err != nil {
		t.Fatal(err)
	}
	if head != "h2-"+b.id || generation != 2 || owner != "agent:corpus" {
		t.Fatalf("archived coordinate %q %d %q, want h2 %d agent:corpus", head, generation, owner, 2)
	}
	if view.loads.Load() != 0 || view.openState(b.id) != nil {
		t.Fatalf("the archive was parsed for its coordinate: loads=%d cached=%v", view.loads.Load(), view.openState(b.id) != nil)
	}
	records := buf.records("conversation coordinate read")
	if len(records) != 1 || records[0]["source"] != "archive_blocks" {
		t.Fatalf("first archive coordinate read: %v, want one archive_blocks record", records)
	}
	if bytes, _ := records[0]["bytes"].(float64); bytes <= 0 || bytes > float64(info.Size())/8 {
		t.Fatalf("the archive coordinate read %v bytes of a %d byte transcript", bytes, info.Size())
	}
	second, err := files.archiveView()
	if err != nil {
		t.Fatal(err)
	}
	head2, generation2, owner2, err := loadCoordinateFrom(ctx, second, b.id)
	if err != nil {
		t.Fatal(err)
	}
	if head2 != head || generation2 != generation || owner2 != owner {
		t.Fatalf("second archive coordinate %q %d %q, want %q %d %q", head2, generation2, owner2, head, generation, owner)
	}
	records = buf.records("conversation coordinate read")
	if len(records) != 2 || records[1]["source"] != "held" || records[1]["bytes"].(float64) != 0 {
		t.Fatalf("second archive coordinate read: %v, want a held record that read nothing", records)
	}
}

// TestCoordinateOfALongChatReadsOnlyItsEnds: a closed chat's coordinate is its newest head, read
// from the end of the file (a small part of it), and not the creation head the file begins with; a
// repeated read costs one stat. The newest turn is 1 MB long so the tail read starts inside it.
func TestCoordinateOfALongChatReadsOnlyItsEnds(t *testing.T) {
	root := t.TempDir()
	b := &corpusBuilder{id: "long-chat"}
	b.start()
	b.turn(1)
	for i := 0; i < 200; i++ {
		b.fact("test_filler", strings.Repeat("f", 8<<10))
	}
	b.admission("op-2", 1)
	b.body("user", 2, "op-2", "u-2", false)
	largeAssistantLine(t, b, 2, "op-2", "a-2", 1<<20)
	b.result("op-2", 2, "h2-"+b.id, "u-2", nil)
	b.head("h2-"+b.id, 2, "a-2")
	writeCorpusFile(t, root, b.id, b.lines)
	info, err := os.Stat(transcriptPath(t, root, b.id))
	if err != nil {
		t.Fatal(err)
	}
	buf := captureLog(t)
	ctx := context.Background()
	cold := coldFiles(t, root)
	head, generation, owner, err := loadCoordinateFrom(ctx, cold, b.id)
	if err != nil {
		t.Fatal(err)
	}
	if head != "h2-"+b.id || generation != 2 || owner != "agent:corpus" {
		t.Fatalf("coordinate %q %d %q, want h2 %d agent:corpus", head, generation, owner, 2)
	}
	if cold.loads.Load() != 0 || cold.openState(b.id) != nil {
		t.Fatalf("the chat was parsed for its coordinate: loads=%d cached=%v", cold.loads.Load(), cold.openState(b.id) != nil)
	}
	records := buf.records("conversation coordinate read")
	if len(records) != 1 || records[0]["source"] != "head_tail" {
		t.Fatalf("coordinate read: %v, want one head_tail record", records)
	}
	if bytes, _ := records[0]["bytes"].(float64); bytes > float64(info.Size())/8 {
		t.Fatalf("the coordinate read %v bytes of a %d byte transcript", bytes, info.Size())
	}
	again, err := NewTranscriptFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := loadCoordinateFrom(ctx, again, b.id); err != nil {
		t.Fatal(err)
	}
	records = buf.records("conversation coordinate read")
	if len(records) != 2 || records[1]["source"] != "held" {
		t.Fatalf("repeated coordinate read: %v, want a held record", records)
	}
}

// TestCoordinateOfALastResultWithNoTrailingHeadFact: the head fact is written after the result and
// its append can fail, so the coordinate is the result line's head when no head fact follows it.
func TestCoordinateOfALastResultWithNoTrailingHeadFact(t *testing.T) {
	root := t.TempDir()
	b := &corpusBuilder{id: "unheaded-chat"}
	b.start()
	b.turn(1)
	b.admission("op-2", 1)
	b.body("user", 2, "op-2", "u-2", false)
	b.body("assistant", 2, "op-2", "a-2", false)
	b.result("op-2", 2, "h2-"+b.id, "u-2", nil) // no head fact after it
	writeCorpusFile(t, root, b.id, b.lines)
	head, generation, _, err := loadCoordinateFrom(context.Background(), coldFiles(t, root), b.id)
	if err != nil {
		t.Fatal(err)
	}
	if head != "h2-"+b.id || generation != 2 {
		t.Fatalf("coordinate %q %d, want the last result's head h2 %d", head, generation, 2)
	}
}

// TestCoordinateMatchesTheWholeReadOfEveryCorpusTranscript: the bounded coordinate read answers
// what a whole read of the same file answers (a head and an owner, or no head at all), for the
// line shapes the transcript corpus covers. Two shapes answer differently on purpose: those are
// the ones a whole read refuses to advance past. A head fact whose pair is missing and a result
// whose payload and line disagree on the generation leave a whole read on an older or creation
// head; the coordinate reads the last statement the file makes, which is what this app does now.
func TestCoordinateMatchesTheWholeReadOfEveryCorpusTranscript(t *testing.T) {
	lastStatement := map[string]func(id string) (string, int64){
		// the trailing head fact states the head the unmatched h1 names
		"head_fact_without_its_pair": func(id string) (string, int64) { return "h1-" + id, 1 },
		// the result as written (generation 2), not refused for disagreeing with its line (1)
		"conflicting_generation_coordinates": func(string) (string, int64) { return "h1", 2 },
	}
	ctx := context.Background()
	for name, build := range transcriptCorpus() {
		t.Run(name, func(t *testing.T) {
			root, id := t.TempDir(), "corpus-"+name
			writeCorpusFile(t, root, id, build(id))
			whole, err := NewTranscriptFiles(root)
			if err != nil {
				t.Fatal(err)
			}
			wantHead, wantGeneration, wantOwner, wantErr := loadCoordinateParsedForTest(ctx, whole, id)
			if stated, differs := lastStatement[name]; differs {
				wantHead, wantGeneration = stated(id)
				wantOwner, wantErr = "agent:corpus", nil
			}
			head, generation, owner, err := loadCoordinateFrom(ctx, coldFiles(t, root), id)
			if (err == nil) != (wantErr == nil) {
				t.Fatalf("bounded read %v, whole read %v", err, wantErr)
			}
			if err != nil {
				return
			}
			if head != wantHead || generation != wantGeneration || owner != wantOwner {
				t.Fatalf("bounded coordinate %q %d %q, whole read %q %d %q", head, generation, owner, wantHead, wantGeneration, wantOwner)
			}
		})
	}
}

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
