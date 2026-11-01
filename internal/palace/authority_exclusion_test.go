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

func TestAuthorityExclusionProjectionReturnsDetachedSortedNodes(t *testing.T) {
	first := authorityExclusionTestNode("b")
	second := authorityExclusionTestNode("a")
	projection := NewAuthorityExclusionProjectionFromClassed([]ClassedSemanticEdge{
		{SemanticEdge: authorityExclusionTestEdge(authorityExclusionTestNode("head-b"), first, RelationSupersedes), Class: EdgeClassSemantic},
		{SemanticEdge: authorityExclusionTestEdge(authorityExclusionTestNode("head-a"), second, RelationDuplicateOf), Class: EdgeClassSemantic},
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
