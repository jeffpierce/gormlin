package conversation

import (
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// This operator-run witness compares the chunk reader against the canonical
// whole-file projection on private copies of the two large real transcripts.
func TestHistoricalWakeCopiesMatchWholeFile(t *testing.T) {
	dir := os.Getenv("GORMLIN_CHUNK_READ_COPIES")
	if dir == "" {
		t.Skip("GORMLIN_CHUNK_READ_COPIES is not set")
	}
	for _, name := range []string{
		"gen-3961336161376438343037383839626665323732313739366132373132333739.jsonl",
		"gen-6361323737373731316337353837653034393262393739353662333964653161.jsonl",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			idBytes, err := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(name, "gen-"), ".jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			id := string(idBytes)
			transcriptID, _ := TranscriptID(id)
			oldFiles := &TranscriptFiles{root: dir, open: map[string]*transcriptFileState{}}
			fileInfo, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			oldStarted := time.Now()
			unlock := oldFiles.lockConv(id, "copy_witness_old")
			state, _, _, err := oldFiles.state(id)
			unlock()
			if err != nil {
				t.Fatal(err)
			}
			oldElapsed := time.Since(oldStarted)
			files := &TranscriptFiles{root: dir, open: map[string]*transcriptFileState{}}
			factNames := map[string]bool{}
			for _, line := range state.ordered {
				if line.Kind == factKinds && line.Fact != factHead {
					factNames[line.Fact] = true
				}
			}
			for name := range factNames {
				var oldValue any
				oldFound, oldErr := readStateFact(id, state, name, &oldValue)
				newRaw, newFound, newErr := files.latestFact(context.Background(), id, name)
				var newValue any
				if newFound {
					newErr = json.Unmarshal(newRaw, &newValue)
				}
				if oldErr != nil || newErr != nil || oldFound != newFound || !reflect.DeepEqual(oldValue, newValue) {
					t.Fatalf("fact %q differs: old=%#v found=%t err=%v new=%#v found=%t err=%v", name, oldValue, oldFound, oldErr, newValue, newFound, newErr)
				}
			}
			refs := make([]string, 0)
			seen := make(map[string]bool)
			add := func(items []seam.InboxItem) {
				for _, item := range items {
					if item.SourceRef != "" && !seen[item.SourceRef] {
						refs = append(refs, item.SourceRef)
						seen[item.SourceRef] = true
					}
				}
			}
			for _, line := range state.ordered {
				if line.Message != nil {
					add(line.Message.InboxItems)
				}
				if line.Kind == "admission" && len(line.Accepted) > 0 {
					var accepted seam.Accepted
					if json.Unmarshal(line.Accepted, &accepted) == nil {
						add(accepted.InboxItems)
					}
				}
			}
			if len(refs) == 0 {
				t.Fatalf("no admission source refs found in %s", name)
			}
			old := canonicalWakeAnswers(id, state)
			started := time.Now()
			got, stats, err := scanWakeSourcesForWitness(context.Background(), files, id, transcriptID, refs)
			if err != nil {
				t.Fatal(err)
			}
			for _, source := range refs {
				if !reflect.DeepEqual(old[source], got[source]) {
					t.Fatalf("source %q mismatch: old=%#v new=%#v", source, old[source], got[source])
				}
			}
			t.Logf("old_parse bytes=%d elapsed_ms=%d cache_populated=%t; chunk_read bytes=%d elapsed_ms=%d chunks=%d decoded=%d cache_populated=%t lock_hold_ms=%d direction=%s stop=%s", fileInfo.Size(), oldElapsed.Milliseconds(), oldFiles.openState(id) != nil, stats.bytes, time.Since(started).Milliseconds(), stats.chunks, stats.lines, files.openState(id) != nil, stats.lockHold.Milliseconds(), stats.direction, stats.stop)
			for index, source := range []string{refs[len(refs)-1], refs[0]} {
				oneStarted := time.Now()
				wake, oneStats, err := files.historicalWakeStats(context.Background(), id, source, time.Time{})
				if err != nil {
					t.Fatal(err)
				}
				position := "newest"
				if index == 1 {
					position = "oldest"
				}
				t.Logf("%s source=%s answer=%t elapsed_ms=%d chunks=%d bytes=%d decoded=%d lock_hold_ms=%d direction=%s stop=%s", position, source, wake != nil, time.Since(oneStarted).Milliseconds(), oneStats.chunks, oneStats.bytes, oneStats.lines, oneStats.lockHold.Milliseconds(), oneStats.direction, oneStats.stop)
			}
			t.Logf("matched %d unique source refs in %s", len(refs), name)
		})
	}
}

func TestReverseTranscriptReaderRejectsTornTail(t *testing.T) {
	dir := t.TempDir()
	files, err := NewTranscriptFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, transcript := "reader", "gen:726561646572"
	path, _, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	value, err := json.Marshal(strings.Repeat("x", 20<<20))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(transcriptFileLine{Version: transcriptFileVersion, EntryID: "large-fact", Kind: "fact", ConversationID: id, TranscriptID: transcript, Fact: "root", Value: value})
	if err != nil {
		t.Fatal(err)
	}
	contents := append(append(raw, '\n'), []byte(`{"not":"complete`)...)
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	var got []transcriptFileLine
	stats, err := files.scanTranscriptNewest(context.Background(), id, transcript, "edge_test", time.Time{}, func(line transcriptFileLine, newest bool) bool {
		if !newest {
			t.Error("plain transcript did not scan newest first")
		}
		got = append(got, line)
		return true
	})
	if !errors.Is(err, io.ErrUnexpectedEOF) || len(got) != 0 {
		t.Fatalf("torn tail result lines=%v err=%v; want strict unexpected EOF", got, err)
	}
	if stats.lines != 0 || stats.stop != "error" || stats.chunks != 1 || stats.bytes != 1 {
		t.Fatalf("scan stats = %+v", stats)
	}
	if files.openState(id) != nil {
		t.Fatal("one-time scan populated the parse cache")
	}
}

func TestReverseTranscriptReaderKeepsSnapshotWhileArchiving(t *testing.T) {
	const id = "reader-archive-mid-scan"
	root, _ := tailFixture(t, id, 2, 0, 0)
	files := tailColdFiles(t, root)
	path, transcriptID, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	state, err := readTranscriptFile(path, id, transcriptID, true)
	if err != nil {
		t.Fatal(err)
	}
	want := len(state.ordered)
	var got []string
	moved := false
	stats, err := files.scanTranscriptNewest(context.Background(), id, transcriptID, "archive_mid_scan", time.Time{}, func(line transcriptFileLine, newest bool) bool {
		if !newest {
			t.Error("active transcript did not scan newest first")
		}
		got = append(got, line.EntryID)
		if !moved {
			moved = true
			if moveErr := files.moveToArchive(id); moveErr != nil {
				t.Errorf("archive during scan: %v", moveErr)
				return false
			}
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != want || stats.stop != "start" {
		t.Fatalf("scan ended without its opened snapshot: lines=%d want=%d stats=%+v", len(got), want, stats)
	}
	if files.openState(id) != nil {
		t.Fatal("scan unexpectedly populated parsed transcript cache")
	}
}

func TestHistoricalReaderStreamsGzipArchivePastLowerBound(t *testing.T) {
	dir := t.TempDir()
	files, err := NewTranscriptFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, transcript := "reader", "gen:726561646572"
	archive, err := files.archivePath(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(archive + gzSuffix)
	if err != nil {
		t.Fatal(err)
	}
	zipper := gzip.NewWriter(out)
	oldAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newAt := oldAt.Add(time.Hour)
	for _, item := range []transcriptFileLine{
		{Version: transcriptFileVersion, EntryID: "old", Kind: "fact", ConversationID: id, TranscriptID: transcript, At: oldAt, Fact: "root", Value: json.RawMessage(`"old"`)},
		{Version: transcriptFileVersion, EntryID: "new", Kind: "fact", ConversationID: id, TranscriptID: transcript, At: newAt, Fact: "root", Value: json.RawMessage(`"new"`)},
	} {
		raw, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := zipper.Write(append(raw, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	if err := zipper.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	var got []transcriptFileLine
	stats, err := files.scanTranscriptNewest(context.Background(), id, transcript, "gzip_test", oldAt.Add(time.Minute), func(line transcriptFileLine, newest bool) bool {
		if newest {
			t.Error("gzip archive was not streamed forward")
		}
		got = append(got, line)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].EntryID != "new" {
		t.Fatalf("decoded lines = %v", got)
	}
	if stats.direction != "forward_gzip" || stats.lines != 1 || files.openState(id) != nil {
		t.Fatalf("scan stats/cache = %+v/%v", stats, files.openState(id))
	}
}

func canonicalWakeAnswers(id string, state *transcriptFileState) map[string]*TranscriptWake {
	projection, err := projectCommitted(id, state.ordered)
	if err != nil {
		panic(err)
	}
	answers := make(map[string]*TranscriptWake)
	for _, line := range state.ordered {
		if line.Kind != "message" || line.Role != "user" || line.Message == nil || !projection.entries[line.EntryID] {
			continue
		}
		for _, item := range line.Message.InboxItems {
			if item.SourceRef == "" {
				continue
			}
			operation := item.OperationID
			if operation == "" {
				operation = seam.OpaqueID(line.Message.OperationID)
			}
			answers[item.SourceRef] = &TranscriptWake{WorkOriginID: item.ItemID, OperationID: operation}
		}
	}
	for _, line := range state.ordered {
		if line.Kind != "result" {
			continue
		}
		for _, wake := range answers {
			if string(wake.OperationID) != line.OperationID {
				continue
			}
			var result seam.Result
			if json.Unmarshal(line.Result, &result) == nil {
				wake.Result = &result
			}
		}
	}
	return answers
}

func scanWakeSourcesForWitness(ctx context.Context, files *TranscriptFiles, id, transcript string, refs []string) (map[string]*TranscriptWake, transcriptScanStats, error) {
	wanted := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		wanted[ref] = struct{}{}
	}
	answers := make(map[string]*TranscriptWake)
	results := make(map[string]transcriptFileLine)
	assistants := make(map[string][]transcriptFileLine)
	var projectionErr error
	stats, err := files.scanTranscriptNewest(ctx, id, transcript, "witness_multi_source", time.Time{}, func(line transcriptFileLine, _ bool) bool {
		if line.Kind == "result" {
			if _, seen := results[line.OperationID]; !seen {
				results[line.OperationID] = line
			}
			assistants[line.OperationID] = nil
			return true
		}
		if line.Kind == "message" && line.Role == "assistant" {
			assistants[line.OperationID] = append(assistants[line.OperationID], line)
			return true
		}
		if line.Kind != "message" || line.Role != "user" || line.Message == nil {
			return true
		}
		for _, item := range line.Message.InboxItems {
			if _, requested := wanted[item.SourceRef]; !requested {
				continue
			}
			if _, already := answers[item.SourceRef]; already {
				continue
			}
			operation := item.OperationID
			if operation == "" {
				operation = seam.OpaqueID(line.Message.OperationID)
			}
			result, ok := results[string(operation)]
			if !ok {
				continue
			}
			wake, valid, pairErr := historicalWakeForMessage(id, line, item, result, assistants[string(operation)])
			if pairErr != nil {
				projectionErr = pairErr
				return false
			}
			if valid {
				answers[item.SourceRef] = wake
			}
		}
		return true
	})
	if projectionErr != nil {
		return nil, stats, projectionErr
	}
	return answers, stats, err
}
