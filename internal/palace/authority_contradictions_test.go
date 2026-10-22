// ported from gormlin-app internal/palace/authority_contradictions_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Travels with authority_contradictions.go, whole file, every assertion unchanged.
package palace

import (
	"reflect"
	"testing"
	"time"
)

func contradictionTestNode(id string) NodeRef {
	return NodeRef{Namespace: "palace", Kind: "document", StableID: id}
}

func contradictionTestEdge(from, to string, retracted bool, evidence string) ClassedSemanticEdge {
	return ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From:         contradictionTestNode(from),
			To:           contradictionTestNode(to),
			RelationType: RelationContradicts,
			Provenance: Provenance{
				Source:    ProvenanceSourceAgent,
				Actor:     "agent:reviewer",
				CreatedAt: time.Date(2026, 8, 13, 20, 0, 0, 0, time.UTC),
			},
			Confidence: 0.8,
			Evidence:   []string{evidence},
			ValidFrom:  time.Date(2026, 8, 13, 20, 1, 0, 0, time.UTC),
			Retracted:  retracted,
		},
		Class: EdgeClassSemantic,
	}
}

func TestResolveContradictionResultsExpandsEitherEndpointAndPreservesClaim(t *testing.T) {
	edge := contradictionTestEdge("left", "right", false, "ticket:42")
	input := []NodeRef{contradictionTestNode("left")}
	got := ResolveContradictionResults(input, []ClassedSemanticEdge{edge})

	wantResults := []NodeRef{contradictionTestNode("left"), contradictionTestNode("right")}
	if !reflect.DeepEqual(got.Results, wantResults) {
		t.Fatalf("results = %#v, want %#v", got.Results, wantResults)
	}
	if len(got.Bundles) != 1 {
		t.Fatalf("bundles = %d, want 1", len(got.Bundles))
	}
	bundle := got.Bundles[0]
	if bundle.Sides != [2]NodeRef{contradictionTestNode("left"), contradictionTestNode("right")} {
		t.Fatalf("sides = %#v, want both endpoints in stable order", bundle.Sides)
	}
	if bundle.Receipt.Action != AuthorityActionConflictBundle {
		t.Fatalf("receipt action = %q, want %q", bundle.Receipt.Action, AuthorityActionConflictBundle)
	}
	claim := bundle.Claim()
	if claim.From != edge.From || claim.To != edge.To ||
		claim.Provenance != edge.Provenance ||
		!reflect.DeepEqual(claim.Evidence, edge.Evidence) {
		t.Fatalf("bundle lost authored claim provenance/evidence: got %#v want %#v", claim, edge)
	}

	fromRight := ResolveContradictionResults([]NodeRef{contradictionTestNode("right")}, []ClassedSemanticEdge{edge})
	if !reflect.DeepEqual(fromRight.Results, []NodeRef{contradictionTestNode("right"), contradictionTestNode("left")}) || len(fromRight.Bundles) != 1 {
		t.Fatalf("target-side result = %#v, want both sides and one bundle", fromRight)
	}
}

func TestResolveContradictionResultsRetractionAndNonSemanticRowsDoNotBundle(t *testing.T) {
	retracted := contradictionTestEdge("a", "b", true, "retracted")
	nonSemantic := contradictionTestEdge("c", "d", false, "citation")
	nonSemantic.Class = EdgeClassCitation
	nonContradiction := contradictionTestEdge("e", "f", false, "other")
	nonContradiction.RelationType = RelationRelatesTo

	got := ResolveContradictionResults([]NodeRef{contradictionTestNode("a"), contradictionTestNode("c"), contradictionTestNode("e")}, []ClassedSemanticEdge{
		retracted, nonSemantic, nonContradiction,
	})
	if len(got.Bundles) != 0 {
		t.Fatalf("bundles = %#v, want none", got.Bundles)
	}
	if len(got.Results) != 3 {
		t.Fatalf("results = %#v, want input nodes unchanged", got.Results)
	}
}

func TestResolveContradictionResultsDoesNotChooseWinnerAndDetachesEvidence(t *testing.T) {
	first := contradictionTestEdge("z", "a", false, "evidence-z")
	second := contradictionTestEdge("m", "n", false, "evidence-m")
	second.Provenance.Actor = "operator:jeff"
	edges := []ClassedSemanticEdge{first, second}
	got := ResolveContradictionResults([]NodeRef{contradictionTestNode("z"), contradictionTestNode("n")}, edges)

	if len(got.Bundles) != 2 {
		t.Fatalf("bundles = %d, want both active claims", len(got.Bundles))
	}
	if got.Bundles[0].Sides[0] != contradictionTestNode("a") || got.Bundles[1].Sides[0] != contradictionTestNode("m") {
		t.Fatalf("bundle order = %#v, want deterministic pair order", got.Bundles)
	}
	for _, bundle := range got.Bundles {
		claim := bundle.Claim()
		if bundle.Sides[0] == claim.From && bundle.Sides[1] == claim.To {
			// Stable side order happens to match this claim's authored direction;
			// the same shape is also valid when it does not, below.
			continue
		}
		if bundle.Sides[0] != claim.To || bundle.Sides[1] != claim.From {
			t.Fatalf("bundle sides are not exactly the two claim endpoints: %#v", bundle)
		}
	}

	edges[0].Evidence[0] = "mutated-input"
	if got.Bundles[0].Claim().Evidence[0] == "mutated-input" {
		t.Fatal("bundle evidence aliases the input edge")
	}
}

func TestBuildContradictionBundlesRequiresAResultEndpoint(t *testing.T) {
	edge := contradictionTestEdge("left", "right", false, "ticket:99")
	got := BuildContradictionBundles([]NodeRef{contradictionTestNode("unrelated")}, []ClassedSemanticEdge{edge})
	if got == nil {
		t.Fatal("bundle-only result is nil; want an empty detached slice")
	}
	if len(got) != 0 {
		t.Fatalf("bundles = %#v, want none for unrelated results", got)
	}
}
