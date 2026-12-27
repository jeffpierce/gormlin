package palace

// graph_cost_bench_test.go - gormlin_bugs:589. What one graph-expanded read
// costs at 30,000 memories: the palace_graph `expand` action
// (GraphContextService.Expand) and recall's per-query evidence stage
// (graphStageQueryCandidates). Run:
//
//	go test ./internal/palace -run '^$' -bench 'BenchmarkGraph(Expand|StageEvidence)30k' -benchmem -benchtime 20x -timeout 30m

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const graphCostMemories = 30000

// graphCostStore writes graphCostMemories memories straight into the engine
// (as whiff_fixture_test.go does; 60,000 journaled mutations would take hours),
// each linked to its successor and to the memory seven places on.
func graphCostStore(b *testing.B) (*Store, []int64) {
	b.Helper()
	ctx := context.Background()
	store, err := Open(ctx, b.TempDir(), "main", slog.New(slog.DiscardHandler))
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	b.Cleanup(func() { _ = store.Close() })
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	ids := make([]int64, 0, graphCostMemories)
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("main")
	if err == nil {
		for i := 0; i < graphCostMemories; i++ {
			id := int64(i + 1)
			subject := fmt.Sprintf("graphcost note %d topic%d", i, i%97)
			engine.Memories[id] = &Memory{ID: id, CreatedAt: at, UpdatedAt: at, MemoryType: "note",
				Subject: subject, Content: subject + " body words"}
			ids = append(ids, id)
		}
		engine.NextID = int64(graphCostMemories + 1)
		link := func(from, to int64) {
			edge := &Edge{SourceID: from, TargetID: to, RelationType: RelationRelatesTo, Class: EdgeClassSemantic,
				Strength: 1, CreatedAt: at, CreatedBy: "palace.graph.mutate"}
			engine.OutEdges[from] = append(engine.OutEdges[from], edge)
			engine.InEdges[to] = append(engine.InEdges[to], edge)
		}
		for i := 0; i+7 < len(ids); i++ {
			link(ids[i], ids[i+1])
			link(ids[i], ids[i+7])
		}
		engine.GraphRevision++
		err = store.saveSnapshotLocked("main")
	}
	store.mu.Unlock()
	if err != nil {
		b.Fatalf("seed: %v", err)
	}
	return store, ids
}
func BenchmarkGraphExpand30k(b *testing.B) {
	store, ids := graphCostStore(b)
	svc := NewGraphContextService(store, nil)
	ctx := context.Background()
	seeds := []int64{ids[15000], ids[100]}
	// One call first, off the clock: a call after the first at the same saved state is what is measured.
	if _, err := svc.Expand(ctx, "main", seeds, AuthorityIntentCurrent, 8, 64); err != nil {
		b.Fatalf("Expand: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := svc.Expand(ctx, "main", seeds, AuthorityIntentCurrent, 8, 64)
		if err != nil {
			b.Fatalf("Expand: %v", err)
		}
		if len(res.Walk.Nodes) == 0 {
			b.Fatal("expand walked nothing")
		}
	}
}

func BenchmarkGraphStageEvidence30k(b *testing.B) {
	store, _ := graphCostStore(b)
	ctx := context.Background()
	view, err := store.AcquireView(ctx, "main")
	if err != nil {
		b.Fatalf("AcquireView: %v", err)
	}
	defer view.Release()
	pool, ordered, _, _, err := recallPool(ctx, view, RecallPoolFilter{Archive: seam.PalaceRecallArchiveActive}, nil)
	if err != nil {
		b.Fatalf("recallPool: %v", err)
	}
	// The corpus builds these once per saved state; a graph-expanded recall reads them.
	stats, anchors := NewFieldStats(), NewAnchorIndex()
	stats.Rebuild(ordered)
	anchors.Rebuild(ordered)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := graphStageQueryCandidates(ctx, view, pool, stats, anchors, VectorCohort{}, "graphcost topic5", nil)
		if err != nil {
			b.Fatalf("graphStageQueryCandidates: %v", err)
		}
		if len(got) == 0 {
			b.Fatal("no candidates")
		}
	}
}
