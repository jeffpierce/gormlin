// ported from gormlin-app internal/palace/authority_lineage_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Travels with authority_lineage.go and keeps every assertion. The two
// WalkLineageFromStore tests are not carried: they assert through the quarry
// SemanticEdgeReadStore, which W does not have — see authority_lineage.go's header
// for the value-level tests that cover the same rules.
package palace

import (
	"reflect"
	"testing"
	"time"
)

func lineageTestNode(id string) NodeRef {
	return NodeRef{Namespace: "palace", Kind: "memory", StableID: id}
}

func lineageTestEdge(from, to string, evidence string) ClassedSemanticEdge {
	return ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From:         lineageTestNode(from),
			To:           lineageTestNode(to),
			RelationType: RelationSupersedes,
			Provenance: Provenance{
				Source:    ProvenanceSourceAgent,
				Actor:     "agent:lineage-test",
				CreatedAt: time.Date(2026, 8, 13, 20, 0, 0, 0, time.UTC),
			},
			Confidence: 0.9,
			Evidence:   []string{evidence},
			ValidFrom:  time.Date(2026, 8, 13, 20, 1, 0, 0, time.UTC),
		},
		Class: EdgeClassSemantic,
	}
}

func TestWalkLineageReturnsBothDirectionsWithReceipts(t *testing.T) {
	current := lineageTestNode("current")
	edges := []ClassedSemanticEdge{
		lineageTestEdge("current", "old", "ticket:old"),
		lineageTestEdge("old", "archived", "ticket:archive"),
		lineageTestEdge("new", "current", "ticket:new"),
		lineageTestEdge("newer", "new", "ticket:newer"),
	}

	got := WalkLineage(current, edges)
	if len(got.Predecessors) != 1 || len(got.Successors) != 1 {
		t.Fatalf("lineage sides = %#v, want one chain in each direction", got)
	}
	if want := []NodeRef{lineageTestNode("old"), lineageTestNode("archived")}; !reflect.DeepEqual(got.Predecessors[0].Nodes, want) {
		t.Fatalf("predecessor nodes = %#v, want %#v", got.Predecessors[0].Nodes, want)
	}
	if want := []NodeRef{lineageTestNode("new"), lineageTestNode("newer")}; !reflect.DeepEqual(got.Successors[0].Nodes, want) {
		t.Fatalf("successor nodes = %#v, want %#v", got.Successors[0].Nodes, want)
	}

	predecessorHop := got.Predecessors[0].Hops[0]
	if predecessorHop.From != current || predecessorHop.To != lineageTestNode("old") || predecessorHop.Direction != EdgeDirectionOutgoing {
		t.Fatalf("predecessor hop = %#v", predecessorHop)
	}
	if predecessorHop.Receipt.Action != AuthorityActionLineageHop {
		t.Fatalf("predecessor receipt action = %q, want %q", predecessorHop.Receipt.Action, AuthorityActionLineageHop)
	}
	predecessorClaim := predecessorHop.Receipt.Edges[0]
	if predecessorClaim.Provenance != predecessorHop.Edge.Provenance ||
		!reflect.DeepEqual(predecessorClaim.Evidence, predecessorHop.Edge.Evidence) ||
		predecessorClaim.Provenance.Actor != "agent:lineage-test" {
		t.Fatalf("predecessor receipt lost typed provenance/evidence: %#v", predecessorHop.Receipt)
	}

	successorHop := got.Successors[0].Hops[0]
	if successorHop.From != current || successorHop.To != lineageTestNode("new") || successorHop.Direction != EdgeDirectionIncoming {
		t.Fatalf("successor hop = %#v", successorHop)
	}
	if successorHop.Edge.From != lineageTestNode("new") || successorHop.Edge.To != current {
		t.Fatalf("successor hop rewrote authored edge: %#v", successorHop.Edge)
	}
}

func TestWalkLineageSurfacesForksAndReachesArchivedPredecessor(t *testing.T) {
	root := lineageTestNode("root")
	edges := []ClassedSemanticEdge{
		lineageTestEdge("root", "branch-b", "b"),
		lineageTestEdge("root", "branch-a", "a"),
		lineageTestEdge("branch-a", "archived-old", "archived"),
	}

	got := WalkLineage(root, edges)
	if len(got.Predecessors) != 2 {
		t.Fatalf("predecessor branches = %#v, want both fork branches", got.Predecessors)
	}
	if got.Predecessors[0].Nodes[0] != lineageTestNode("branch-a") || got.Predecessors[1].Nodes[0] != lineageTestNode("branch-b") {
		t.Fatalf("fork branch order/nodes = %#v, want deterministic a and b branches", got.Predecessors)
	}
	if !reflect.DeepEqual(got.Predecessors[0].Nodes, []NodeRef{lineageTestNode("branch-a"), lineageTestNode("archived-old")}) {
		t.Fatalf("archived predecessor was not reachable: %#v", got.Predecessors[0].Nodes)
	}
}

func TestWalkLineageSkipsRetractedAndNonSemanticRows(t *testing.T) {
	root := lineageTestNode("root")
	active := lineageTestEdge("root", "active", "active")
	retracted := lineageTestEdge("root", "retracted", "retracted")
	retracted.Retracted = true
	wrongClass := lineageTestEdge("root", "citation", "citation")
	wrongClass.Class = EdgeClassCitation
	wrongRelation := lineageTestEdge("root", "related", "related")
	wrongRelation.RelationType = RelationRelatesTo

	got := WalkLineage(root, []ClassedSemanticEdge{retracted, wrongClass, wrongRelation, active})
	if len(got.Predecessors) != 1 || !reflect.DeepEqual(got.Predecessors[0].Nodes, []NodeRef{lineageTestNode("active")}) {
		t.Fatalf("filtered predecessors = %#v, want only active semantic supersedes", got.Predecessors)
	}
	if len(got.Successors) != 0 {
		t.Fatalf("filtered successors = %#v, want none", got.Successors)
	}
}

func TestWalkLineageDetachesReceiptFieldsAndTerminatesCycles(t *testing.T) {
	a := lineageTestEdge("a", "b", "original")
	b := lineageTestEdge("b", "a", "cycle")
	input := []ClassedSemanticEdge{a, b}

	got := WalkLineage(lineageTestNode("a"), input)
	if len(got.Predecessors) != 1 || len(got.Predecessors[0].Hops) != 2 {
		t.Fatalf("cycle walk = %#v, want finite two-hop predecessor route", got.Predecessors)
	}
	input[0].Evidence[0] = "mutated input"
	got.Predecessors[0].Hops[0].Receipt.Edges[0].Evidence[0] = "mutated receipt"
	if got.Predecessors[0].Hops[0].Edge.Evidence[0] != "original" {
		t.Fatal("receipt evidence aliases hop edge or input")
	}
}

func TestWalkLineageIsDeterministicAcrossInputOrder(t *testing.T) {
	root := lineageTestNode("root")
	edges := []ClassedSemanticEdge{
		lineageTestEdge("root", "z", "z"),
		lineageTestEdge("root", "a", "a"),
		lineageTestEdge("a", "old", "old"),
	}
	first := WalkLineage(root, edges)
	second := WalkLineage(root, []ClassedSemanticEdge{edges[2], edges[0], edges[1]})
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("input order changed lineage output:\nfirst=%#v\nsecond=%#v", first, second)
	}
}
