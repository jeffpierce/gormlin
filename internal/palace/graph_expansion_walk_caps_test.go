// W-native; no quarry provenance. Split from
// graph_expansion_walk_contracts_test.go at a function boundary for CLAUDE.md's
// 300-line bound; that file's header carries the manifest row-294 not-carried
// note that governs both halves. This half holds the cap/no-scoring assertions
// and the graph-context wire assertions.
package palace

import (
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestGraph_HighDegreeHubGetsNoQueryIndependentBoost is the quarry test of the
// same name at W's layer. The walk does no scoring and no relevance judgment, so
// connectivity buys a hub nothing: it is admitted or not by relation policy
// alone, its neighbors are ordered by the canonical node string rather than by
// degree, and every cap it hits records its candidate and taken counts — with a
// zero taken count reported, not omitted.
func TestGraph_HighDegreeHubGetsNoQueryIndependentBoost(t *testing.T) {
	f := newExpansionFixture(t)
	seed := f.memory("seed")
	hub := f.memory("hub")
	f.link(seed, hub, RelationAmends)
	for i := 0; i < 6; i++ {
		leaf := f.memory(fmt.Sprintf("leaf %d", i))
		f.link(hub, leaf, RelationAmends)
	}
	// An unregistered relation off the hub: storable through graph mutation, never
	// walkable, so the hub's extra degree changes nothing.
	unwalkable := f.memory("unwalkable neighbour")
	f.link(hub, unwalkable, RelationDerivedFrom)

	// A fanout cap of 2 at the hub: the walk records the cap with both counts.
	reply, err := f.service.ExpandGraph(f.ctx, expandRequest([]int64{seed}, "current", 2, 64))
	if err != nil {
		t.Fatalf("ExpandGraph: %v", err)
	}
	for _, path := range reply.Paths {
		if path.Node == fmt.Sprintf("main/memory/%d", unwalkable) {
			t.Fatal("an unwalkable relation was traversed because its endpoint was well connected")
		}
	}
	sawFanout := false
	for _, hit := range reply.CapHits {
		if hit.Kind != GraphExpansionCapFanout {
			continue
		}
		sawFanout = true
		if hit.Candidates <= hit.Taken {
			t.Fatalf("fanout cap hit = %d candidates, %d taken; a hit means candidates exceeded taken", hit.Candidates, hit.Taken)
		}
		if hit.At == "" {
			t.Fatalf("cap hit does not name the node it fired at: %+v", hit)
		}
	}
	if !sawFanout {
		t.Fatal("a 2-wide fanout cap over a 7-neighbour hub recorded no cap hit")
	}

	// A zero visited-node cap is valid and takes nothing, and the walk says so
	// with a zero taken count rather than omitting the hit.
	none, err := f.service.ExpandGraph(f.ctx, expandRequest([]int64{seed}, "current", 16, 0))
	if err != nil {
		t.Fatalf("ExpandGraph(zero visited cap): %v", err)
	}
	if len(none.Paths) != 0 || none.VisitedNodes != 0 {
		t.Fatalf("zero visited cap admitted %d paths over %d nodes, want 0 and 0",
			len(none.Paths), none.VisitedNodes)
	}
	zeroTaken := false
	for _, hit := range none.CapHits {
		if hit.Kind == GraphExpansionCapVisitedNode && hit.Taken == 0 {
			zeroTaken = true
		}
	}
	if !zeroTaken {
		t.Fatalf("zero visited cap recorded no cap hit with taken=0: %+v", none.CapHits)
	}

	// A negative cap is an error, never a normalized zero.
	negative := -1
	bad := expandRequest([]int64{seed}, "current", 16, 64)
	bad.FanoutCap = &negative
	if _, err := f.service.ExpandGraph(f.ctx, bad); err == nil {
		t.Fatal("a negative fanout cap was accepted")
	} else if code, cause := crosslinkCause(t, err); code != seam.CodeProtocolUnqualified || cause != "graph_expand_cap_negative" {
		t.Fatalf("negative cap = %s/%s, want %s/graph_expand_cap_negative", code, cause, seam.CodeProtocolUnqualified)
	}

	// Both caps are required: an absent one is a refusal, not a default the caller
	// never chose.
	missing := seam.PalaceGraphExpandQuery{Database: "main", SeedIDs: []int64{seed}, Intent: "current"}
	if _, err := f.service.ExpandGraph(f.ctx, missing); err == nil {
		t.Fatal("an expansion with no caps was accepted")
	} else if _, cause := crosslinkCause(t, err); cause != "graph_expand_cap_required" {
		t.Fatalf("absent caps cause = %q, want graph_expand_cap_required", cause)
	}
}

// TestGraphContextReportsCapAndLowerBoundLabel covers the context action's wire
// contract: the effective node cap is REPORTED as 30 plus seeds, nodes come back
// in ascending memory id, and OmittedNodes is labelled a lower bound at every
// depth other than 1.
func TestGraphContextReportsCapAndLowerBoundLabel(t *testing.T) {
	f := newExpansionFixture(t)
	seed := f.memory("seed")
	for i := 0; i < 4; i++ {
		leaf := f.memory(fmt.Sprintf("leaf %d", i))
		f.link(seed, leaf, RelationRelatesTo)
	}

	reply, err := f.service.GraphContext(f.ctx, seam.PalaceGraphContextQuery{
		Database: "main", SeedIDs: []int64{seed}, Depth: 1, Mode: "full"})
	if err != nil {
		t.Fatalf("GraphContext: %v", err)
	}
	if reply.NodeCap != maxGraphNodes+1 {
		t.Fatalf("node cap = %d, want %d (30 plus seeds)", reply.NodeCap, maxGraphNodes+1)
	}
	if reply.OmittedNodesLowerBound {
		t.Fatal("depth 1 labelled OmittedNodes a lower bound; it is exact there")
	}
	if len(reply.Nodes) != 5 {
		t.Fatalf("rendered %d nodes, want 5", len(reply.Nodes))
	}
	for i := 1; i < len(reply.Nodes); i++ {
		if reply.Nodes[i-1].MemoryID >= reply.Nodes[i].MemoryID {
			t.Fatalf("nodes are not in ascending memory id: %+v", reply.Nodes)
		}
	}
	if reply.Nodes[0].Node != fmt.Sprintf("main/memory/%d", reply.Nodes[0].MemoryID) {
		t.Fatalf("node identity = %q, want main/memory/<id>", reply.Nodes[0].Node)
	}
	if reply.TotalEdges != 4 || len(reply.Edges) != 4 {
		t.Fatalf("total edges = %d with %d rendered, want 4 and 4", reply.TotalEdges, len(reply.Edges))
	}
	if !reply.UntrustedData {
		t.Fatal("a graph context reply must be marked untrusted_data")
	}

	deep, err := f.service.GraphContext(f.ctx, seam.PalaceGraphContextQuery{
		Database: "main", SeedIDs: []int64{seed}, Depth: 2})
	if err != nil {
		t.Fatalf("GraphContext(depth 2): %v", err)
	}
	if !deep.OmittedNodesLowerBound {
		t.Fatal("depth 2 did not label OmittedNodes a lower bound")
	}
	if deep.Mode != graphContextModeSummary {
		t.Fatalf("default mode = %q, want summary", deep.Mode)
	}

	// Refusals: an unknown mode, an out-of-range depth and an empty seed list.
	for _, bad := range []struct {
		in    seam.PalaceGraphContextQuery
		cause string
	}{
		{seam.PalaceGraphContextQuery{Database: "main", SeedIDs: []int64{seed}, Mode: "graph"}, "graph_context_mode_invalid"},
		{seam.PalaceGraphContextQuery{Database: "main", SeedIDs: []int64{seed}, Depth: 9}, "graph_context_depth_invalid"},
		{seam.PalaceGraphContextQuery{Database: "main"}, "graph_seeds_empty"},
		{seam.PalaceGraphContextQuery{Database: "main", SeedIDs: []int64{seed, seed}}, "graph_seed_duplicate"},
	} {
		if _, err := f.service.GraphContext(f.ctx, bad.in); err == nil {
			t.Fatalf("%s: expected a refusal", bad.cause)
		} else if _, cause := crosslinkCause(t, err); cause != bad.cause {
			t.Fatalf("cause = %q, want %q", cause, bad.cause)
		}
	}
}
