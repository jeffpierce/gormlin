package palace

// legacy_browser_history_rollback_test.go - the one-time wipe across a rollback
// to 33237eb8, which does not know the wipe, and a second upgrade.

import (
	"bytes"
	"context"
	"encoding/gob"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// snapshot33237eb8 is snapshotData as 33237eb8 declares it. Gob drops every
// stored field it does not name, exactly as that build does on load. Do not
// add fields to it.
type snapshot33237eb8 struct {
	Name                 string
	PersistenceLineageID string
	AppliedWALSequence   uint64
	Memories             map[int64]*Memory
	NextID               int64
	GraphRevision        uint64
	OutEdges             map[int64][]*Edge
	InEdges              map[int64][]*Edge
	BrowserImports       map[string]browserAnswerImport
	InstructionSnapshots map[string]instructionSnapshot
	EmbeddingReceipts    map[string]semanticEmbeddingReceipt
	AutoEmbeds           map[int64]autoEmbedJob
	IndexRuns            map[string]indexRun
	GraphReceipts        map[string]graphMutationReceipt
}

// rewriteAs33237eb8 loads the database through that build's shape and saves
// what it kept with a full checkpoint.
func rewriteAs33237eb8(t *testing.T, s *Store) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.readExistingEngineLocked(legacyWipeDB)
	if err != nil {
		t.Fatal(err)
	}
	var stored, rewritten bytes.Buffer
	var old snapshot33237eb8
	if err := gob.NewEncoder(&stored).Encode(engine); err != nil {
		t.Fatal(err)
	}
	if err := gob.NewDecoder(&stored).Decode(&old); err != nil {
		t.Fatal(err)
	}
	if err := gob.NewEncoder(&rewritten).Encode(&old); err != nil {
		t.Fatal(err)
	}
	next, err := decodeSnapshotBytes(rewritten.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.commitSnapshotCandidateLocked(legacyWipeDB, next, "rollback_test"); err != nil {
		t.Fatal(err)
	}
}

// legacyWipeClearHistory deletes every visit the way both builds' Clear history
// does (internal/browser/library ClearHistory): Recent, then Delete per row.
func legacyWipeClearHistory(t *testing.T, s *Store) {
	t.Helper()
	rows, err := s.Recent(context.Background(), legacyWipeDB, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range rows {
		if m.MemoryType != "history" {
			t.Fatalf("Recent holds a row that is not a visit: %+v", m)
		}
		if err := s.Delete(context.Background(), legacyWipeDB, m.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func legacyWipeTotal(t *testing.T, s *Store) int {
	t.Helper()
	page, err := s.QueryMemories(context.Background(), seam.PalaceMemoryQuery{Database: legacyWipeDB, Archive: "all", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	return page.Total
}

func TestLegacyHistoryWipeStaysDoneAfterOlderBuildRewrites(t *testing.T) {
	ctx, dir, logs := context.Background(), t.TempDir(), &strings.Builder{}
	s := legacyWipeStore(t, dir, logs)
	reopen := func() {
		t.Helper()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s = legacyWipeStore(t, dir, logs)
	}
	legacyWipeSave(t, s, "history", "old-visit")
	if err := s.ClearLegacyHistory(ctx, legacyWipeDB, "history"); err != nil {
		t.Fatal(err)
	}
	if n := legacyWipeTotal(t, s); n != 0 {
		t.Fatalf("after the wipe the database counts %d memories, want 0", n)
	}

	// Clear history in this build, then the rollback: the older build rewrites
	// the file, clears history itself, and saves a newer visit.
	legacyWipeSave(t, s, "history", "between")
	legacyWipeClearHistory(t, s)
	reopen()
	rewriteAs33237eb8(t, s)
	legacyWipeSave(t, s, "history", "between")
	legacyWipeClearHistory(t, s)
	legacyWipeSave(t, s, "history", "new-visit")
	rewriteAs33237eb8(t, s)

	// The second upgrade.
	reopen()
	if err := s.ClearLegacyHistory(ctx, legacyWipeDB, "history"); err != nil {
		t.Fatal(err)
	}
	if got, n := legacyWipeSubjects(t, s), legacyWipeTotal(t, s); got != "new-visit" || n != 1 {
		t.Fatalf("after the second upgrade: %q, %d memories; want the new visit kept", got, n)
	}
	if n := strings.Count(logs.String(), "legacy browser history cleared"); n != 1 {
		t.Fatalf("wipe receipts = %d, want 1", n)
	}
}
