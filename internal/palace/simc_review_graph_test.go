package palace

// simc_review_graph_test.go — the review of 35e97d803 (Prime ruling, gormlin_bugs:518):
// R1 recall graph_context / graph_expand with archive=active never return an
// archived memory reached by a stored edge and never spend a cap on one;
// R4 stored edges get the graph context node cap first at every depth;
// R5 recall graph_expand walks unclassified stored rows, counted "unclassified".
// Each compiles and fails on 35e97d803.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func simcLink(t *testing.T, store *Store, source, target int64, relation string) {
	t.Helper()
	strength := 1.0
	if _, err := store.MutateGraph(context.Background(), seam.PalaceGraphMutation{CommandID: fmt.Sprintf("link-%d-%d-%s", source, target, relation),
		Database: "main", Action: seam.PalaceGraphLink, SourceID: source, TargetID: target, RelationType: relation, Strength: &strength}); err != nil {
		t.Fatal(err)
	}
}

func simcSave(t *testing.T, store *Store, subject, content string, archived bool) int64 {
	t.Helper()
	receipt, err := store.MutateMemory(context.Background(), seam.PalaceMemoryMutation{CommandID: "save-" + subject, Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: content, Archived: archived}})
	if err != nil {
		t.Fatal(err)
	}
	return receipt.Memory.ID
}

func simcRecall(t *testing.T, store *Store, opts seam.RecallOptions) seam.PalaceRecallPage {
	t.Helper()
	page, err := NewRecallService(store, nil, nil, nil, slog.New(slog.DiscardHandler)).RecallSingle(context.Background(),
		seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: opts})
	if err != nil {
		t.Fatal(err)
	}
	return page
}

// R1: archived memories reached by semantic and citation rows are neither nodes
// nor cap spenders in recall graph_context, under either intent; 34 archived
// neighbors with lower ids would otherwise fill the 31-node cap ahead of live.
func TestRecallGraphContextActiveIgnoresArchivedEvenViaStoredEdges(t *testing.T) {
	store := similarityTestOpenStore(t)
	seed := simcSave(t, store, "zebrafinch seed", "zebrafinch notes", false)
	archived := map[int64]bool{}
	for i := 0; i < 33; i++ {
		id := simcSave(t, store, fmt.Sprintf("old %d", i), fmt.Sprintf("retired item %d", i), true)
		simcLink(t, store, seed, id, RelationRelatesTo)
		archived[id] = true
	}
	cited := simcSave(t, store, "old cited", "retired citation target", true)
	simcAddStoredEdge(t, store, seed, cited, RelationReferences, EdgeClassCitation)
	archived[cited] = true
	live := simcSave(t, store, "live neighbour", "kept item", false)
	simcLink(t, store, seed, live, RelationRelatesTo)
	for _, intent := range []string{"current", "historical"} {
		page := simcRecall(t, store, seam.RecallOptions{Query: "zebrafinch", Archive: seam.PalaceRecallArchiveActive,
			AuthorityIntent: intent, GraphContext: true})
		var reply seam.PalaceGraphContextReply
		if err := json.Unmarshal(page.GraphContext, &reply); err != nil {
			t.Fatalf("%s: graph_context %s: %v", intent, page.GraphContext, err)
		}
		reachedLive := false
		for _, node := range reply.Nodes {
			if archived[node.MemoryID] || node.IsArchived {
				t.Fatalf("%s: archived memory %d returned as a graph_context node", intent, node.MemoryID)
			}
			reachedLive = reachedLive || node.MemoryID == live
		}
		if !reachedLive || reply.Truncated {
			t.Fatalf("%s: live neighbour reached=%v truncated=%v: archived memories spent the cap (%+v)", intent, reachedLive, reply.Truncated, reply.Nodes)
		}
	}
}

// R1: recall graph_expand with archive=active offers the walk no edge to an
// archived memory, so 9 archived neighbors cannot spend the fanout cap of 8.
func TestRecallGraphExpandActiveDropsArchivedBeforeTheWalk(t *testing.T) {
	store := similarityTestOpenStore(t)
	seed := simcSave(t, store, "zebrafinch seed", "zebrafinch notes", false)
	for i := 0; i < 9; i++ {
		simcLink(t, store, seed, simcSave(t, store, fmt.Sprintf("old %d", i), fmt.Sprintf("retired item %d", i), true), RelationRelatesTo)
	}
	simcLink(t, store, seed, simcSave(t, store, "live neighbour", "kept item", false), RelationRelatesTo)
	page := simcRecall(t, store, seam.RecallOptions{Query: "zebrafinch", Archive: seam.PalaceRecallArchiveActive, GraphExpand: true})
	if len(page.GraphBundles) != 1 {
		t.Fatalf("graph bundles = %+v", page.GraphBundles)
	}
	var bundle struct {
		WalkLimited     bool           `json:"walk_limited"`
		EdgeClassCounts map[string]int `json:"edge_class_counts"`
		SkippedArchived int            `json:"skipped_archived"`
	}
	if err := json.Unmarshal(page.GraphBundles[0].Bundle, &bundle); err != nil {
		t.Fatal(err)
	}
	if bundle.EdgeClassCounts["semantic"] != 1 || bundle.WalkLimited || bundle.SkippedArchived != 9 {
		t.Fatalf("walk offered %v (want 1 semantic edge), walk_limited %v, skipped_archived %d (want 9)",
			bundle.EdgeClassCounts, bundle.WalkLimited, bundle.SkippedArchived)
	}
}

// R4: 35 derived neighbors at hop 1 must not crowd out a node a stored edge
// reaches at hop 2; derived edges fill only what stored edges leave.
func TestGraphContextStoredEdgesGetTheCapFirstAtEveryDepth(t *testing.T) {
	f := newSimcFixture(t, 36)
	seed := f.add(t, "seed", simcPlane(36, 0, 1, 1))
	for k := 1; k <= 35; k++ {
		f.add(t, fmt.Sprintf("near %d", k), simcPlane(36, 0, k, 0.9))
	}
	hop1 := similarityTestSaveMemory(t, f.store, "main", "save-hop1", "stored hop one")
	hop2 := similarityTestSaveMemory(t, f.store, "main", "save-hop2", "stored hop two")
	simcLink(t, f.store, seed, hop1, RelationRelatesTo)
	simcLink(t, f.store, hop1, hop2, RelationRelatesTo)
	reply, err := NewGraphContextService(f.store, slog.New(slog.DiscardHandler)).GraphContext(context.Background(),
		seam.PalaceGraphContextQuery{Database: "main", SeedIDs: []int64{seed}, Depth: 2, Mode: "full"})
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[int64]bool{}
	for _, node := range reply.Nodes {
		nodes[node.MemoryID] = true
	}
	if !nodes[hop1] || !nodes[hop2] || len(reply.Nodes) != reply.NodeCap || !reply.Truncated {
		t.Fatalf("hop1 %v, hop2 %v, nodes %d of cap %d, truncated %v: stored hop-2 node crowded out by derived edges",
			nodes[hop1], nodes[hop2], len(reply.Nodes), reply.NodeCap, reply.Truncated)
	}
}

// R5: an unclassified stored row (unlabeled legacy data) is walked by recall
// graph_expand and counted under "unclassified".
func TestRecallGraphExpandWalksUnclassifiedRows(t *testing.T) {
	store := similarityTestOpenStore(t)
	seed := simcSave(t, store, "zebrafinch seed", "zebrafinch notes", false)
	legacy := simcSave(t, store, "legacy neighbour", "imported item", false)
	simcAddStoredEdge(t, store, seed, legacy, "legacy_made_up", EdgeClassUnclassified)
	view, err := store.AcquireView(context.Background(), "main")
	if err != nil {
		t.Fatal(err)
	}
	_, graph, skipped, err := GraphAndAuthorityClaims(context.Background(), "main", view)
	view.Release()
	if err != nil || skipped != 0 || len(graph) != 1 {
		t.Fatalf("graph claims = %d (want the unclassified row), skipped %d, %v", len(graph), skipped, err)
	}
	from, _ := NewNodeRef("main", legacyNodeKind, recallStableID(seed))
	want, _ := NewNodeRef("main", legacyNodeKind, recallStableID(legacy))
	walk, err := WalkGraphExpansion([]NodeRef{from}, graph, NewGraphExpansionPolicy(AuthorityIntentCurrent), 8, 64)
	reached := false
	for _, node := range walk.Nodes {
		reached = reached || node.Node == want
	}
	if err != nil || !reached {
		t.Fatalf("walk over the unclassified row reached %v (%+v), %v", reached, walk.Nodes, err)
	}
	page := simcRecall(t, store, seam.RecallOptions{Query: "zebrafinch", GraphExpand: true})
	var bundle struct {
		EdgeClassCounts map[string]int `json:"edge_class_counts"`
	}
	if len(page.GraphBundles) != 1 || json.Unmarshal(page.GraphBundles[0].Bundle, &bundle) != nil || bundle.EdgeClassCounts["unclassified"] != 1 {
		t.Fatalf("recall graph_expand edge_class_counts = %v, want unclassified:1", bundle.EdgeClassCounts)
	}
}
