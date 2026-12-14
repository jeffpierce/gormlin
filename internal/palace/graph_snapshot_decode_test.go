package palace

import (
	"context"
	"encoding/gob"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// These are deliberately independent of the production compatibility types:
// the payload is shaped like a pre-clean-room snapshot.
type legacyGraphProbeEdge struct {
	SourceID      int64
	TargetID      int64
	RelationType  string
	Class         uint8
	Strength      float64
	CreatedAt     time.Time
	CreatedBy     string
	Bidirectional bool
	Metadata      map[string]interface{}
}

type legacyGraphProbeSnapshot struct {
	Name                 string
	Memories             map[int64]*Memory
	NextID               int64
	PersistenceLineageID string
	AppliedWALSequence   uint64
	OutEdges             map[int64][]*legacyGraphProbeEdge
	InEdges              map[int64][]*legacyGraphProbeEdge
	BrowserImports       map[string]browserAnswerImport
	InstructionSnapshots map[string]instructionSnapshot
	MemoryReceipts       map[string]memoryMutationReceipt
	EmbeddingReceipts    map[string]semanticEmbeddingReceipt
	IndexRuns            map[string]indexRun
	// The old index command ledger: no longer decoded, but a snapshot that
	// still carries it must open.
	IndexReceipts      map[string]legacyIndexReceiptProbe
	IndexControlReplay map[string]legacyIndexReceiptProbe
}

type legacyIndexReceiptProbe struct {
	CommandID, Database, RunID, Action string
	AppliedAttempt                     int
}

func writeProbeGob(t *testing.T, path string, value any) []byte {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := gob.NewEncoder(f).Encode(value); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestGraphQueryOpensUnsignedLegacySnapshotWithoutRewrite(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 9, 21, 17, 0, 0, 0, time.UTC)
	legacy := legacyGraphProbeSnapshot{
		Name: "legacy", NextID: 3, PersistenceLineageID: "legacy-lineage", AppliedWALSequence: 7,
		Memories:             map[int64]*Memory{1: {ID: 1, Subject: "legacy root", UpdatedAt: now}, 2: {ID: 2, Subject: "legacy target", UpdatedAt: now}},
		OutEdges:             map[int64][]*legacyGraphProbeEdge{1: {{SourceID: 1, TargetID: 2, RelationType: "related", Class: 4, Strength: .8, CreatedAt: now}}},
		InEdges:              map[int64][]*legacyGraphProbeEdge{2: {{SourceID: 1, TargetID: 2, RelationType: "related", Class: 4, Strength: .8, CreatedAt: now}}},
		BrowserImports:       map[string]browserAnswerImport{"answer": {SourceKey: "answer", MemoryID: 2}},
		InstructionSnapshots: map[string]instructionSnapshot{"instruction": {Database: "legacy", MemoryID: 1, Digest: "d"}},
		MemoryReceipts:       map[string]memoryMutationReceipt{"memory": {CommandID: "memory"}},
		EmbeddingReceipts:    map[string]semanticEmbeddingReceipt{"embedding": {}},
		IndexRuns:            map[string]indexRun{"run": {}},
		IndexReceipts:        map[string]legacyIndexReceiptProbe{"index": {CommandID: "index"}},
		IndexControlReplay:   map[string]legacyIndexReceiptProbe{"control": {CommandID: "control", Action: "stop", AppliedAttempt: 1}},
	}
	path := filepath.Join(dir, "legacy.gob")
	encoded := writeProbeGob(t, path, &legacy)
	decoded, err := decodeSnapshotBytes(encoded)
	if err != nil || decoded.PersistenceLineageID != legacy.PersistenceLineageID || decoded.AppliedWALSequence != legacy.AppliedWALSequence {
		t.Fatalf("compatibility decode journal identity = %q/%d, want %q/%d: %v",
			decoded.PersistenceLineageID, decoded.AppliedWALSequence, legacy.PersistenceLineageID, legacy.AppliedWALSequence, err)
	}
	// A no-WAL open is a valid legacy base only at sequence zero.
	legacy.AppliedWALSequence = 0
	before := writeProbeGob(t, path, &legacy)

	store, err := Open(context.Background(), dir, "legacy", nil)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	page, err := store.QueryGraph(context.Background(), seam.PalaceGraphQuery{Database: "legacy", MemoryID: 1, Direction: "outgoing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Edges) != 1 || page.Edges[0].ClassValue != 4 || page.Edges[0].Class != "suggestion" {
		t.Fatalf("unexpected graph page: %+v", page)
	}
	engine := store.engines["legacy"]
	if engine == nil || len(engine.BrowserImports) != 1 || len(engine.InstructionSnapshots) != 1 || len(engine.EmbeddingReceipts) != 1 || len(engine.IndexRuns) != 1 {
		t.Fatalf("snapshot maps were not preserved: %+v", engine)
	}
	if engine.PersistenceLineageID != legacy.PersistenceLineageID || engine.AppliedWALSequence != legacy.AppliedWALSequence {
		t.Fatalf("journal identity was lost during graph-class compatibility decode: %q/%d", engine.PersistenceLineageID, engine.AppliedWALSequence)
	}
	if !reflect.DeepEqual(engine.BrowserImports, legacy.BrowserImports) ||
		!reflect.DeepEqual(engine.InstructionSnapshots, legacy.InstructionSnapshots) ||
		!reflect.DeepEqual(engine.EmbeddingReceipts, legacy.EmbeddingReceipts) ||
		!reflect.DeepEqual(engine.IndexRuns, legacy.IndexRuns) {
		t.Fatal("legacy snapshot receipt keys or values changed during decoding")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("legacy query path rewrote the native snapshot")
	}
}

func TestGraphQuerySignedUnknownAndCorruptControls(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 9, 21, 17, 0, 0, 0, time.UTC)
	signed := &snapshotData{Name: "signed", Memories: map[int64]*Memory{1: {ID: 1, Subject: "signed root", UpdatedAt: now}}, OutEdges: map[int64][]*Edge{1: {{SourceID: 1, TargetID: 1, RelationType: "negative", Class: EdgeClass(-7), Strength: .1, CreatedAt: now}, {SourceID: 1, TargetID: 1, RelationType: "unknown", Class: EdgeClass(11), Strength: .2, CreatedAt: now}}}, InEdges: map[int64][]*Edge{1: {{SourceID: 1, TargetID: 1, RelationType: "negative", Class: EdgeClass(-7), Strength: .1, CreatedAt: now}, {SourceID: 1, TargetID: 1, RelationType: "unknown", Class: EdgeClass(11), Strength: .2, CreatedAt: now}}}}
	writeProbeGob(t, filepath.Join(dir, "signed.gob"), signed)
	store, err := Open(context.Background(), dir, "signed", nil)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	page, err := store.QueryGraph(context.Background(), seam.PalaceGraphQuery{Database: "signed", MemoryID: 1, Direction: "outgoing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Edges) != 2 || page.Edges[0].ClassValue != -7 || page.Edges[1].ClassValue != 11 {
		t.Fatalf("signed class values changed: %+v", page.Edges)
	}

	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, "bad.gob"), []byte("not a gob"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), badDir, "bad", nil); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("corrupt snapshot was not refused: %v", err)
	}
}
