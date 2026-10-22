package palace

import (
	"reflect"
	"testing"
)

func authorityExclusionTestNode(id string) NodeRef {
	return NodeRef{Namespace: "palace", Kind: "memory", StableID: id}
}

func authorityExclusionTestEdge(from, to NodeRef, relation string) SemanticEdge {
	return SemanticEdge{From: from, To: to, RelationType: relation}
}

func TestAuthorityExclusionProjectionUsesActiveAuthorityTargets(t *testing.T) {
	old := authorityExclusionTestNode("old")
	edges := []SemanticEdge{
		authorityExclusionTestEdge(authorityExclusionTestNode("new"), old, RelationSupersedes),
		authorityExclusionTestEdge(authorityExclusionTestNode("copy"), old, RelationDuplicateOf),
		authorityExclusionTestEdge(authorityExclusionTestNode("amendment"), old, RelationAmends),
		authorityExclusionTestEdge(authorityExclusionTestNode("context"), old, RelationRelatesTo),
		func() SemanticEdge {
			edge := authorityExclusionTestEdge(authorityExclusionTestNode("retracted"), old, RelationSupersedes)
			edge.Retracted = true
			return edge
		}(),
	}

	projection := NewAuthorityExclusionProjection(edges)
	if !projection.IsExcluded(old) {
		t.Fatal("active supersedes/duplicate_of target was not excluded")
	}
	if projection.IsExcluded(authorityExclusionTestNode("new")) {
		t.Fatal("source node was excluded instead of the target")
	}
	if got := projection.ExcludedNodes(); !reflect.DeepEqual(got, []NodeRef{old}) {
		t.Fatalf("ExcludedNodes() = %#v, want only %#v", got, []NodeRef{old})
	}
}

func TestAuthorityExclusionProjectionRebuildRemovesRetractedClaim(t *testing.T) {
	from := authorityExclusionTestNode("new")
	target := authorityExclusionTestNode("old")
	edge := authorityExclusionTestEdge(from, target, RelationSupersedes)
	projection := NewAuthorityExclusionProjection([]SemanticEdge{edge})
	if !projection.IsExcluded(target) {
		t.Fatal("active claim did not exclude target")
	}

	edge.Retracted = true
	projection.Rebuild([]SemanticEdge{edge})
	if projection.IsExcluded(target) {
		t.Fatal("retracted claim left a stranded exclusion after rebuild")
	}

	edge.Retracted = false
	projection.Rebuild([]SemanticEdge{edge})
	if !projection.IsExcluded(target) {
		t.Fatal("rebuilding an active claim did not restore exclusion")
	}
}

func TestAuthorityExclusionProjectionForksExcludeWithAnyActiveHead(t *testing.T) {
	target := authorityExclusionTestNode("old")
	first := authorityExclusionTestEdge(authorityExclusionTestNode("head-a"), target, RelationSupersedes)
	second := authorityExclusionTestEdge(authorityExclusionTestNode("head-b"), target, RelationSupersedes)
	projection := NewAuthorityExclusionProjection([]SemanticEdge{first, second})
	if !projection.IsExcluded(target) {
		t.Fatal("fork target was not excluded")
	}

	first.Retracted = true
	projection.Rebuild([]SemanticEdge{first, second})
	if !projection.IsExcluded(target) {
		t.Fatal("target became searchable while one fork head remained active")
	}

	second.Retracted = true
	projection.Rebuild([]SemanticEdge{first, second})
	if projection.IsExcluded(target) {
		t.Fatal("target remained excluded after every claiming head was retracted")
	}
}

func TestAuthorityExclusionProjectionClassIsolation(t *testing.T) {
	target := authorityExclusionTestNode("old")
	from := authorityExclusionTestNode("new")
	rows := []ClassedSemanticEdge{
		{SemanticEdge: authorityExclusionTestEdge(from, target, RelationSupersedes), Class: EdgeClassCitation},
		{SemanticEdge: authorityExclusionTestEdge(from, target, RelationDuplicateOf), Class: EdgeClassSuggestion},
	}

	projection := NewAuthorityExclusionProjectionFromClassed(rows)
	if projection.IsExcluded(target) {
		t.Fatal("non-semantic class became an authority exclusion")
	}

	rows = append(rows, ClassedSemanticEdge{
		SemanticEdge: authorityExclusionTestEdge(from, target, RelationSupersedes),
		Class:        EdgeClassSemantic,
	})
	projection.RebuildClassed(rows)
	if !projection.IsExcluded(target) {
		t.Fatal("semantic authority row did not become an exclusion")
	}
}

func TestAuthorityExclusionStatusKeepsManualArchiveSeparate(t *testing.T) {
	target := authorityExclusionTestNode("old")
	projection := NewAuthorityExclusionProjection(nil)

	manual := projection.Status(target, true)
	if !manual.ManualArchived || manual.DerivedExcluded {
		t.Fatalf("manual status = %#v, want manual-only state", manual)
	}
	if manual.ExcludedFromSearch(false) == false || manual.ExcludedFromSearch(true) {
		t.Fatal("IncludeArchived did not preserve existing manual archive behavior")
	}
	if projection.IsSearchCandidate(target, true, false) || !projection.IsSearchCandidate(target, true, true) {
		t.Fatal("manual archive candidate policy is incorrect")
	}

	projection.Rebuild([]SemanticEdge{
		authorityExclusionTestEdge(authorityExclusionTestNode("new"), target, RelationSupersedes),
	})
	derived := projection.Status(target, true)
	if !derived.ManualArchived || !derived.DerivedExcluded {
		t.Fatalf("combined status = %#v, want both states visible", derived)
	}
	if !derived.ExcludedFromSearch(true) || projection.IsSearchCandidate(target, false, true) {
		t.Fatal("IncludeArchived incorrectly overrode derived exclusion")
	}
}

func TestAuthorityExclusionProjectionReturnsDetachedSortedNodes(t *testing.T) {
	first := authorityExclusionTestNode("b")
	second := authorityExclusionTestNode("a")
	projection := NewAuthorityExclusionProjection([]SemanticEdge{
		authorityExclusionTestEdge(authorityExclusionTestNode("head-b"), first, RelationSupersedes),
		authorityExclusionTestEdge(authorityExclusionTestNode("head-a"), second, RelationDuplicateOf),
	})

	want := []NodeRef{second, first}
	got := projection.ExcludedNodes()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExcludedNodes() = %#v, want deterministic order %#v", got, want)
	}
	got[0] = authorityExclusionTestNode("mutated")
	if again := projection.ExcludedNodes(); !reflect.DeepEqual(again, want) {
		t.Fatalf("mutating returned nodes changed projection: %#v", again)
	}
}
