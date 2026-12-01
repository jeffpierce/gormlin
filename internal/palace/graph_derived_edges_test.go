package palace

// graph_derived_edges_test.go — graph context, graph expand, graph query and
// the incremental-equals-full invariant over the similarity projection's
// derived "similar" edges, with stored citation rows present (Jeff 2026-12-01:
// "no edges means no graph"). Citation rows are written straight into the test
// snapshot; nothing here depends on the citation writer.

import (
	"context"
	"log/slog"
	"math/rand"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func simcAddStoredEdge(t *testing.T, store *Store, source, target int64, relation string, class EdgeClass) {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()
	engine, err := store.readExistingEngineLocked("main")
	if err != nil {
		t.Fatal(err)
	}
	candidate := cloneSnapshot(engine)
	edge := &Edge{SourceID: source, TargetID: target, RelationType: relation, Class: class, Strength: 1,
		CreatedAt: time.Now().UTC(), CreatedBy: "auto-ref"}
	candidate.OutEdges[source] = append(candidate.OutEdges[source], edge)
	candidate.InEdges[target] = append(candidate.InEdges[target], edge)
	candidate.GraphRevision++
	store.engines["main"] = candidate
	if err := store.saveSnapshotLocked("main"); err != nil {
		t.Fatal(err)
	}
}

// Graph context from a seed returns its live similar neighbors as derived
// edges, the stored citation row as class citation, archived near-duplicates
// nowhere, and per-class counts.
func TestGraphContextTraversesDerivedSimilarAndCitationRows(t *testing.T) {
	f := newSimcFixture(t, 4)
	source := f.add(t, "source", simcPlane(4, 0, 1, 1))
	archived := map[int64]bool{}
	for i := 0; i < 9; i++ {
		id := f.add(t, "dup"+string(rune('a'+i)), simcPlane(4, 0, 2, 0.99-float64(i)*0.004))
		f.archive(t, id)
		archived[id] = true
	}
	var live []int64
	for i := 0; i < 12; i++ {
		live = append(live, f.add(t, "live"+string(rune('a'+i)), simcPlane(4, 0, 3, 0.92-float64(i)*0.02)))
	}
	cited := f.add(t, "cited", simcPlane(4, 1, 2, 0.9)) // orthogonal to source: no similarity
	simcAddStoredEdge(t, f.store, source, cited, RelationReferences, EdgeClassCitation)

	svc := NewGraphContextService(f.store, slog.New(slog.DiscardHandler))
	reply, err := svc.GraphContext(context.Background(), seam.PalaceGraphContextQuery{Database: "main",
		SeedIDs: []int64{source}, Depth: 1, Mode: "full"})
	if err != nil {
		t.Fatal(err)
	}
	if reply.SimilarityState != similarityDerivedReady {
		t.Fatalf("similarity_state = %q", reply.SimilarityState)
	}
	outgoing, citation := 0, false
	for _, edge := range reply.Edges {
		if archived[edge.Source] || archived[edge.Target] {
			t.Fatalf("edge %+v touches an archived memory", edge)
		}
		if edge.Derived && edge.Source == source {
			outgoing++
			if edge.RelationType != RelationSimilar || edge.Class != "similarity" {
				t.Fatalf("derived edge = %+v", edge)
			}
		}
		if edge.Target == cited && edge.Class == "citation" && !edge.Derived {
			citation = true
		}
	}
	if outgoing != 10 || !citation {
		t.Fatalf("outgoing derived = %d (want 10), citation row present = %v: %+v", outgoing, citation, reply.Edges)
	}
	for _, node := range reply.Nodes {
		if archived[node.MemoryID] {
			t.Fatalf("archived node %d in graph context", node.MemoryID)
		}
	}
	if reply.EdgeClassCounts["citation"] != 1 || reply.EdgeClassCounts[graphDerivedClassName] < 10 {
		t.Fatalf("edge_class_counts = %v", reply.EdgeClassCounts)
	}

	// graph expand walks the same derived edges with a derived-edge receipt.
	fan, visited := 16, 64
	expand, err := svc.ExpandGraph(context.Background(), seam.PalaceGraphExpandQuery{Database: "main",
		SeedIDs: []int64{source}, FanoutCap: &fan, VisitedNodeCap: &visited})
	if err != nil {
		t.Fatal(err)
	}
	derivedHop, citedHop := false, false
	for _, path := range expand.Paths {
		last := path.Hops[len(path.Hops)-1]
		if last.RelationType == RelationSimilar && path.ReceiptComplete && path.Evidence[len(path.Evidence)-1] == "similar:outgoing:"+graphReasonDerivedEdge {
			derivedHop = true
		}
		if last.ClassName == "citation" {
			citedHop = true
		}
	}
	if !derivedHop || !citedHop || expand.EdgeClassCounts["citation"] != 1 {
		t.Fatalf("expand derived hop %v, citation hop %v, counts %v", derivedHop, citedHop, expand.EdgeClassCounts)
	}

	// graph query lists stored rows and, apart, the derived neighbors.
	page, err := f.store.QueryGraph(context.Background(), seam.PalaceGraphQuery{Database: "main", MemoryID: source, Direction: "outgoing"})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.DerivedEdges) != 10 || !page.DerivedEdges[0].Derived || page.DerivedEdges[0].Target.ID != live[0] {
		t.Fatalf("graph query stored total %d, derived %d (%+v)", page.Total, len(page.DerivedEdges), page.DerivedEdges)
	}
}

// projection.go: incremental maintenance is allowed only if a full rebuild of
// the same Generation produces identical state. Random edits, archives and
// inserts; after each, the maintained lists equal a fresh full build.
func TestSimilarityIncrementalEqualsFullRebuild(t *testing.T) {
	f := newSimcFixture(t, 8)
	f.policy = SimilarityPolicy{Threshold: 0.3, TopK: 5}
	rng := rand.New(rand.NewSource(7))
	vector := func() []float32 {
		v := make([]float32, 8)
		for i := range v {
			v[i] = float32(rng.NormFloat64())
		}
		return v
	}
	var ids []int64
	for i := 0; i < 40; i++ {
		ids = append(ids, f.add(t, "m"+string(rune('A'+i)), vector()))
	}
	f.neighbors(t, ids[0], 0)
	full := f.logs.count(`"rebuild_cause"`)
	for step := 0; step < 12; step++ {
		switch step % 3 {
		case 0:
			similarityTestSetVector(t, f.store, "main", ids[rng.Intn(len(ids))], vector())
		case 1:
			f.archive(t, ids[rng.Intn(len(ids))])
		default:
			ids = append(ids, f.add(t, "n"+string(rune('A'+step)), vector()))
		}
		f.neighbors(t, ids[0], 0)
		view, err := f.store.AcquireView(context.Background(), "main")
		if err != nil {
			t.Fatal(err)
		}
		corpus, err := newSimilarityCorpus(context.Background(), view, similarityTestCohort(8), false)
		if err != nil {
			t.Fatal(err)
		}
		want, err := similarityBuildInMemory(context.Background(), corpus, f.policy)
		view.Release()
		if err != nil {
			t.Fatal(err)
		}
		if got := f.lists(t); !reflect.DeepEqual(got, want.neighbors) {
			t.Fatalf("step %d: incremental lists differ from a full rebuild\n got %v\nwant %v", step, got, want.neighbors)
		}
	}
	if f.logs.count(`"rebuild_cause"`) != full {
		t.Fatal("an incremental step fell back to a full rebuild")
	}
}
