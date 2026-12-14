package palace

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGraphQueryMissingMemoryUsesMemoryNotFound(t *testing.T) {
	store, err := Open(context.Background(), t.TempDir(), "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	_, err = store.QueryGraph(context.Background(), seam.PalaceGraphQuery{Database: "main", MemoryID: 999999})
	var got seam.TypedError
	if !errors.As(err, &got) || got.Code != seam.CodeProtocolUnqualified || got.Message != "memory 999999 does not exist in main" {
		t.Fatalf("graph query missing id = %v", err)
	}
}

func TestGraphQueryBothHandlesIncomingBeforeSelfAndPreservesDuplicates(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 9, 21, 17, 5, 0, 0, time.UTC)
	markerA := map[string]interface{}{"marker": "a"}
	markerB := map[string]interface{}{"marker": "b"}
	selfA := &Edge{SourceID: 1, TargetID: 1, RelationType: "self", Class: 1, Strength: .9, CreatedAt: now, Metadata: markerA}
	selfB := &Edge{SourceID: 1, TargetID: 1, RelationType: "self", Class: 1, Strength: .9, CreatedAt: now, Metadata: markerB}
	dupA := &Edge{SourceID: 1, TargetID: 2, RelationType: "related", Class: 1, Strength: .8, CreatedAt: now, Metadata: markerA}
	dupB := &Edge{SourceID: 1, TargetID: 2, RelationType: "related", Class: 1, Strength: .8, CreatedAt: now, Metadata: markerB}
	incoming := &Edge{SourceID: 2, TargetID: 1, RelationType: "back", Class: 9, Strength: .7, CreatedAt: now}
	// The unmatched selfB must scan past the appended incoming row. Scanning
	// the growing result slice here caused the original usedSelf index panic.
	snapshot := &snapshotData{Name: "self", Memories: map[int64]*Memory{1: {ID: 1, Subject: "root", UpdatedAt: now}, 2: {ID: 2, Subject: "other", UpdatedAt: now}}, OutEdges: map[int64][]*Edge{1: {selfA, dupA, dupB}}, InEdges: map[int64][]*Edge{1: {incoming, selfA, selfB}, 2: {dupA, dupB}}}
	writeProbeGob(t, filepath.Join(dir, "self.gob"), snapshot)
	store, err := Open(context.Background(), dir, "self", nil)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	page, err := store.QueryGraph(context.Background(), seam.PalaceGraphQuery{Database: "self", MemoryID: 1, Direction: "both", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Edges) != 5 || page.Total != 5 {
		t.Fatalf("unexpected both-direction count: total=%d edges=%d", page.Total, len(page.Edges))
	}
	var selfCount, duplicateCount, unknownCount int
	for _, edge := range page.Edges {
		if edge.Source.ID == 1 && edge.Target.ID == 1 {
			selfCount++
		}
		if edge.Source.ID == 1 && edge.Target.ID == 2 {
			duplicateCount++
		}
		if edge.ClassValue == 9 {
			unknownCount++
		}
	}
	if selfCount != 2 || duplicateCount != 2 || unknownCount != 1 {
		t.Fatalf("row multiplicity/class changed: %+v", page.Edges)
	}
	loaded := store.engines["self"]
	if loaded == nil || len(loaded.OutEdges[1]) != 3 || loaded.OutEdges[1][1].Metadata["marker"] != "a" || loaded.OutEdges[1][2].Metadata["marker"] != "b" {
		t.Fatalf("duplicate metadata rows were not preserved: %+v", loaded)
	}
}
