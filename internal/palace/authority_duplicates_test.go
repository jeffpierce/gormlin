// ported from gormlin-app internal/palace/authority_duplicates_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Travels with authority_duplicates.go, whole file, every assertion unchanged.
// One fixture helper moved: semanticReadNode lived in the quarry's
// graph_semantic_read_test.go, whose subject (the quarry SemanticEdgeReadStore) the
// port manifest lists as not ported, so the two-line NodeRef builder is declared
// here instead. It is a fixture, not a read path, and every assertion that uses it
// is unchanged.
package palace

import (
	"errors"
	"reflect"
	"testing"
)

// semanticReadNode builds a canonical NodeRef; these collapse tests only need the
// endpoints to be distinct and comparable.
func semanticReadNode(id string) NodeRef {
	return NodeRef{Namespace: "palace", Kind: "memory", StableID: id}
}

func duplicateTestEdge(from, to NodeRef, retracted bool) ClassedSemanticEdge {
	return ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From:         from,
			To:           to,
			RelationType: RelationDuplicateOf,
			Retracted:    retracted,
		},
		Class: EdgeClassSemantic,
	}
}

func TestCollapseDuplicateResultsResolvesChainAndKeepsDirectHistory(t *testing.T) {
	a := semanticReadNode("a")
	b := semanticReadNode("b")
	c := semanticReadNode("c")
	edges := []ClassedSemanticEdge{duplicateTestEdge(a, b, false), duplicateTestEdge(b, c, false)}

	// The candidate pool represents the already-applied exclusion projection:
	// only the surviving canonical result is supplied. The direct view still
	// exposes the omitted duplicate nodes by id.
	view, err := CollapseDuplicateResults([]DuplicateCandidate{{Node: c, Result: "canonical"}}, edges)
	if err != nil {
		t.Fatalf("CollapseDuplicateResults: %v", err)
	}
	if len(view.Results) != 1 || view.Results[0].Node != c || view.Results[0].Result != "canonical" {
		t.Fatalf("collapsed results = %#v, want one canonical result", view.Results)
	}
	receipt := view.Results[0].Receipt
	if receipt.Action != AuthorityActionDuplicateCollapse {
		t.Fatalf("receipt action = %q, want %q", receipt.Action, AuthorityActionDuplicateCollapse)
	}
	if subject, ok := receipt.SubjectNode(); !ok || subject != c || !reflect.DeepEqual(receipt.Nodes, []NodeRef{a, b}) {
		t.Fatalf("receipt = %#v, want canonical c absorbing a and b", receipt)
	}
	if len(receipt.Edges) != 2 {
		t.Fatalf("receipt contains %d claims, want both chain edges", len(receipt.Edges))
	}

	for _, duplicate := range []struct {
		node   NodeRef
		target NodeRef
	}{{a, c}, {b, c}} {
		access, ok := view.Direct(duplicate.node)
		if !ok {
			t.Fatalf("Direct(%s) missing", duplicate.node.StableID)
		}
		if access.Canonical != duplicate.target || len(access.DuplicateOf) != 1 {
			t.Fatalf("Direct(%s) = %#v, want canonical %s and one visible claim", duplicate.node.StableID, access, duplicate.target.StableID)
		}
		if access.DuplicateOf[0].RelationType != RelationDuplicateOf || access.DuplicateOf[0].To != map[NodeRef]NodeRef{a: b, b: c}[duplicate.node] {
			t.Fatalf("Direct(%s) claim = %#v, want duplicate_of relationship", duplicate.node.StableID, access.DuplicateOf[0])
		}
	}
}

func TestCollapseDuplicateResultsRetractionRestoresIndependentStanding(t *testing.T) {
	a := semanticReadNode("a")
	b := semanticReadNode("b")
	edges := []ClassedSemanticEdge{duplicateTestEdge(a, b, true)}

	view, err := CollapseDuplicateResults([]DuplicateCandidate{
		{Node: a, Result: "a"},
		{Node: b, Result: "b"},
	}, edges)
	if err != nil {
		t.Fatalf("CollapseDuplicateResults: %v", err)
	}
	if len(view.Results) != 2 || view.Results[0].Node != a || view.Results[1].Node != b {
		t.Fatalf("results after retraction = %#v, want independent a and b", view.Results)
	}
	if len(view.Results[0].Receipt.Nodes) != 0 || len(view.Results[1].Receipt.Nodes) != 0 {
		t.Fatalf("retracted claim still absorbed a document: %#v", view.Results)
	}
	access, ok := view.Direct(a)
	if !ok || access.Canonical != a || len(access.DuplicateOf) != 1 || !access.DuplicateOf[0].Retracted {
		t.Fatalf("direct retracted record = %#v, want independent a with visible retracted history", access)
	}
}

func TestCollapseDuplicateResultsIgnoresNonSemanticAndRetractedForAbsorption(t *testing.T) {
	a := semanticReadNode("a")
	b := semanticReadNode("b")
	c := semanticReadNode("c")
	edges := []ClassedSemanticEdge{
		duplicateTestEdge(a, b, false),
		duplicateTestEdge(b, c, true),
		{SemanticEdge: SemanticEdge{From: a, To: c, RelationType: RelationDuplicateOf}, Class: EdgeClassCitation},
	}

	view, err := CollapseDuplicateResults([]DuplicateCandidate{{Node: a}, {Node: b}, {Node: c}}, edges)
	if err != nil {
		t.Fatalf("CollapseDuplicateResults: %v", err)
	}
	if len(view.Results) != 2 || view.Results[0].Node != b || view.Results[1].Node != c {
		t.Fatalf("results = %#v, want a collapsed into b while b and c remain separate", view.Results)
	}
	if !reflect.DeepEqual(view.Results[0].Receipt.Nodes, []NodeRef{a}) {
		t.Fatalf("b receipt = %#v, want only a", view.Results[0].Receipt.Nodes)
	}
	if len(view.Results[1].Receipt.Nodes) != 0 {
		t.Fatalf("c receipt = %#v, want no absorption from retracted/non-semantic claims", view.Results[1].Receipt.Nodes)
	}
}

func TestCollapseDuplicateResultsRejectsForksAndCycles(t *testing.T) {
	a := semanticReadNode("a")
	b := semanticReadNode("b")
	c := semanticReadNode("c")
	cases := []struct {
		name  string
		edges []ClassedSemanticEdge
		want  error
	}{
		{name: "fork", edges: []ClassedSemanticEdge{duplicateTestEdge(a, b, false), duplicateTestEdge(a, c, false)}, want: ErrDuplicateCollapseFork},
		{name: "cycle", edges: []ClassedSemanticEdge{duplicateTestEdge(a, b, false), duplicateTestEdge(b, a, false)}, want: ErrDuplicateCollapseCycle},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CollapseDuplicateResults(nil, tc.edges)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want errors.Is(..., %v)", err, tc.want)
			}
		})
	}
}
