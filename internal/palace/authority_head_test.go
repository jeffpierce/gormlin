// ported from gormlin-app internal/palace/authority_head_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Travels with authority_head.go and keeps every assertion. Only
// TestResolveCanonicalHeadsFromStoreUsesActiveIncomingClaims is not carried: it
// asserts through the quarry SemanticEdgeReadStore, which W does not have — see
// authority_head.go's header for the value-level tests that cover the same rule.
package palace

import "testing"

func supersessionHeadTestNode(id string) NodeRef {
	return NodeRef{Namespace: "palace", Kind: "memory", StableID: id}
}

func supersessionHeadTestEdge(from, to NodeRef, class EdgeClass, retracted bool) ClassedSemanticEdge {
	return ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From:         from,
			To:           to,
			RelationType: RelationSupersedes,
			Retracted:    retracted,
		},
		Class: class,
	}
}

func TestResolveCanonicalHeadsFollowsSupersessionChain(t *testing.T) {
	old := supersessionHeadTestNode("old")
	middle := supersessionHeadTestNode("middle")
	newest := supersessionHeadTestNode("newest")

	got := ResolveCanonicalHeads(old, []ClassedSemanticEdge{
		supersessionHeadTestEdge(middle, old, EdgeClassSemantic, false),
		supersessionHeadTestEdge(newest, middle, EdgeClassSemantic, false),
	})

	if len(got) != 1 || got[0] != newest {
		t.Fatalf("heads = %#v, want only newest node %#v", got, newest)
	}
}

func TestResolveCanonicalHeadsReturnsEveryForkHead(t *testing.T) {
	base := supersessionHeadTestNode("base")
	left := supersessionHeadTestNode("left")
	right := supersessionHeadTestNode("right")
	leftNewer := supersessionHeadTestNode("left-newer")

	got := ResolveCanonicalHeads(base, []ClassedSemanticEdge{
		supersessionHeadTestEdge(left, base, EdgeClassSemantic, false),
		supersessionHeadTestEdge(right, base, EdgeClassSemantic, false),
		supersessionHeadTestEdge(leftNewer, left, EdgeClassSemantic, false),
	})

	if len(got) != 2 {
		t.Fatalf("heads = %#v, want two heads", got)
	}
	want := map[NodeRef]bool{leftNewer: false, right: false}
	for _, head := range got {
		if _, ok := want[head]; !ok {
			t.Fatalf("unexpected head %#v in %#v", head, got)
		}
		if want[head] {
			t.Fatalf("head %#v returned more than once: %#v", head, got)
		}
		want[head] = true
	}
	for head, seen := range want {
		if !seen {
			t.Fatalf("missing head %#v in %#v", head, got)
		}
	}
}

func TestResolveCanonicalHeadsIgnoresRetractedAndNonSemanticClaims(t *testing.T) {
	base := supersessionHeadTestNode("base")
	ignored := supersessionHeadTestNode("ignored")

	got := ResolveCanonicalHeads(base, []ClassedSemanticEdge{
		supersessionHeadTestEdge(ignored, base, EdgeClassSemantic, true),
		supersessionHeadTestEdge(ignored, base, EdgeClassCitation, false),
	})

	if len(got) != 1 || got[0] != base {
		t.Fatalf("heads = %#v, want the original node %#v", got, base)
	}
}

func TestResolveCanonicalHeadsCycleTerminatesWithoutInventingAHead(t *testing.T) {
	a := supersessionHeadTestNode("a")
	b := supersessionHeadTestNode("b")

	got := ResolveCanonicalHeads(a, []ClassedSemanticEdge{
		supersessionHeadTestEdge(b, a, EdgeClassSemantic, false),
		supersessionHeadTestEdge(a, b, EdgeClassSemantic, false),
	})

	if len(got) != 0 {
		t.Fatalf("heads = %#v, want no head for a closed active cycle", got)
	}
}
