package conversation

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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
			logs := captureLog(t)
			factStarted := time.Now()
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
			factElapsed := time.Since(factStarted)
			var factBytes, factChunks, factLines, factReceipts int64
			for _, receipt := range logs.records("conversation historical transcript scan") {
				if !strings.HasPrefix(receipt["source_ref"].(string), "fact_") {
					continue
				}
				factBytes += int64(receipt["bytes_read"].(float64))
				factChunks += int64(receipt["chunks"].(float64))
				factLines += int64(receipt["lines_decoded"].(float64))
				factReceipts++
			}
			if factReceipts != int64(len(factNames)) {
				t.Fatalf("fact scans logged %d receipts for %d facts", factReceipts, len(factNames))
			}
			t.Logf("facts old_parse bytes=%d elapsed_ms=%d cache_populated=%t; chunk_latest bytes=%d elapsed_ms=%d chunks=%d decoded=%d receipts=%d cache_populated=%t", fileInfo.Size(), oldElapsed.Milliseconds(), oldFiles.openState(id) != nil, factBytes, factElapsed.Milliseconds(), factChunks, factLines, factReceipts, files.openState(id) != nil)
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
			t.Logf("old_parse bytes=%d elapsed_ms=%d cache_populated=%t; chunk_read bytes=%d elapsed_ms=%d chunks=%d decoded=%d cache_populated=%t wait_ms=%d direction=%s stop=%s", fileInfo.Size(), oldElapsed.Milliseconds(), oldFiles.openState(id) != nil, stats.bytes, time.Since(started).Milliseconds(), stats.chunks, stats.lines, files.openState(id) != nil, stats.lockWait.Milliseconds(), stats.direction, stats.stop)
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
				t.Logf("%s source=%s answer=%t elapsed_ms=%d chunks=%d bytes=%d decoded=%d wait_ms=%d direction=%s stop=%s", position, source, wake != nil, time.Since(oneStarted).Milliseconds(), oneStats.chunks, oneStats.bytes, oneStats.lines, oneStats.lockWait.Milliseconds(), oneStats.direction, oneStats.stop)
			}
			t.Logf("matched %d unique source refs in %s", len(refs), name)
		})
	}
}
