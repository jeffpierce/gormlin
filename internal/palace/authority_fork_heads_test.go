// ported from gormlin-app internal/palace/authority_fork_heads_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// Travels with authority_fork_heads.go, whole file, every assertion unchanged.
package palace

import (
	"reflect"
	"testing"
	"time"
)

func forkHeadsTestNode(namespace, kind, stableID string) NodeRef {
	return NodeRef{Namespace: namespace, Kind: kind, StableID: stableID}
}

// forkHeadsTestEdge authors "head supersedes lineage": a supersedes claim is
// stored from the newer node to the older one, so the lineage is the target.
func forkHeadsTestEdge(head, lineage NodeRef, validFrom time.Time, retracted bool) ClassedSemanticEdge {
	return ClassedSemanticEdge{
		SemanticEdge: SemanticEdge{
			From:         head,
			To:           lineage,
			RelationType: RelationSupersedes,
			ValidFrom:    validFrom,
			Retracted:    retracted,
		},
		Class: EdgeClassSemantic,
	}
}

func TestSortForkHeadsUsesCanonicalNodeRefStringAndPreservesInput(t *testing.T) {
	input := []NodeRef{
		forkHeadsTestNode("palace", "memory", "z"),
		forkHeadsTestNode("palace", "memory", "a"),
		forkHeadsTestNode("archive", "memory", "q"),
		forkHeadsTestNode("palace", "agent", "z"),
	}
	wantInput := append([]NodeRef(nil), input...)

	got := SortForkHeads(input)
	want := []NodeRef{
		forkHeadsTestNode("archive", "memory", "q"),
		forkHeadsTestNode("palace", "agent", "z"),
		forkHeadsTestNode("palace", "memory", "a"),
		forkHeadsTestNode("palace", "memory", "z"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sorted heads = %#v, want %#v", got, want)
	}
	if !reflect.DeepEqual(input, wantInput) {
		t.Fatalf("SortForkHeads mutated input: got %#v, want %#v", input, wantInput)
	}
}

func TestPresentForkHeadsPreservesEveryHeadIncludingDuplicates(t *testing.T) {
	lineage := forkHeadsTestNode("palace", "memory", "lineage")
	input := []NodeRef{
		forkHeadsTestNode("palace", "memory", "head-z"),
		forkHeadsTestNode("palace", "memory", "head-a"),
		forkHeadsTestNode("palace", "memory", "head-a"),
	}

	receipt := PresentForkHeads(lineage, input)
	wantHeads := []NodeRef{
		forkHeadsTestNode("palace", "memory", "head-a"),
		forkHeadsTestNode("palace", "memory", "head-a"),
		forkHeadsTestNode("palace", "memory", "head-z"),
	}
	if receipt.Action != AuthorityActionForkPresentation {
		t.Fatalf("action = %q, want %q", receipt.Action, AuthorityActionForkPresentation)
	}
	if subject, ok := receipt.SubjectNode(); !ok || subject != lineage {
		t.Fatalf("subject = %#v (%v), want %#v", subject, ok, lineage)
	}
	if !reflect.DeepEqual(receipt.Nodes, wantHeads) {
		t.Fatalf("presented heads = %#v, want %#v", receipt.Nodes, wantHeads)
	}
	if len(receipt.Nodes) != len(input) {
		t.Fatalf("presented %d heads from %d inputs; no head may be collapsed", len(receipt.Nodes), len(input))
	}

	receipt.Nodes[0] = forkHeadsTestNode("mutated", "memory", "head")
	if input[0] == receipt.Nodes[0] {
		t.Fatal("presentation heads alias the input slice")
	}
}

func TestPresentSupersessionForkHeadsIsClockFreeAndRetainsActiveBranches(t *testing.T) {
	lineageA := forkHeadsTestNode("palace", "memory", "lineage-a")
	lineageSingle := forkHeadsTestNode("palace", "memory", "lineage-single")
	lineageZ := forkHeadsTestNode("palace", "memory", "lineage-z")
	headA := forkHeadsTestNode("palace", "memory", "head-a")
	headM := forkHeadsTestNode("palace", "memory", "head-m")
	headZ := forkHeadsTestNode("palace", "memory", "head-z")
	base := time.Date(2026, 8, 13, 0, 0, 0, 0, time.UTC)

	retractedHead := forkHeadsTestEdge(headZ, lineageA, base.Add(96*time.Hour), true)
	derivedRow := forkHeadsTestEdge(headM, lineageZ, base.Add(120*time.Hour), false)
	derivedRow.Class = EdgeClassSuggestion

	first := []ClassedSemanticEdge{
		forkHeadsTestEdge(headZ, lineageZ, base.Add(72*time.Hour), false),
		forkHeadsTestEdge(headM, lineageA, base.Add(24*time.Hour), false),
		forkHeadsTestEdge(headA, lineageZ, base.Add(48*time.Hour), false),
		forkHeadsTestEdge(headA, lineageA, base, false),
		retractedHead,
		derivedRow,
		{
			SemanticEdge: SemanticEdge{
				From: headZ, To: lineageA, RelationType: RelationRelatesTo,
				ValidFrom: base.Add(144 * time.Hour),
			},
			Class: EdgeClassSemantic,
		},
		forkHeadsTestEdge(forkHeadsTestNode("palace", "memory", "single"), lineageSingle, base, false),
	}

	// Re-timestamping every claim must not move a single head: the ordering
	// is derived from NodeRef identity and never from a clock.
	second := append([]ClassedSemanticEdge(nil), first...)
	for index := range second {
		second[index].ValidFrom = base.Add(time.Duration(1000-index) * time.Hour)
	}

	gotFirst := PresentSupersessionForkHeads(first)
	gotSecond := PresentSupersessionForkHeads(second)
	if !reflect.DeepEqual(gotFirst, gotSecond) {
		t.Fatalf("presentation changed when only claim timestamps changed: first=%#v second=%#v", gotFirst, gotSecond)
	}

	if len(gotFirst) != 2 {
		t.Fatalf("fork presentations = %#v, want exactly the two forked lineages", gotFirst)
	}
	for index, want := range []struct {
		lineage NodeRef
		heads   []NodeRef
	}{
		{lineage: lineageA, heads: []NodeRef{headA, headM}},
		{lineage: lineageZ, heads: []NodeRef{headA, headZ}},
	} {
		subject, ok := gotFirst[index].SubjectNode()
		if !ok || subject != want.lineage {
			t.Fatalf("presentation %d subject = %#v (%v), want %#v", index, subject, ok, want.lineage)
		}
		if !reflect.DeepEqual(gotFirst[index].Nodes, want.heads) {
			t.Fatalf("presentation %d heads = %#v, want %#v", index, gotFirst[index].Nodes, want.heads)
		}
	}
}

// The fork presentation and the head resolver must agree about what a head
// is. This is the cross-leaf contract: a lineage is presented as forked
// exactly when resolving its canonical heads yields more than one head, and
// the two node sets are identical.
func TestPresentSupersessionForkHeadsAgreesWithResolveCanonicalHeads(t *testing.T) {
	lineage := forkHeadsTestNode("palace", "memory", "lineage")
	headA := forkHeadsTestNode("palace", "memory", "head-a")
	headB := forkHeadsTestNode("palace", "memory", "head-b")
	base := time.Date(2026, 8, 13, 0, 0, 0, 0, time.UTC)

	edges := []ClassedSemanticEdge{
		forkHeadsTestEdge(headB, lineage, base.Add(time.Hour), false),
		forkHeadsTestEdge(headA, lineage, base, false),
	}

	presentations := PresentSupersessionForkHeads(edges)
	if len(presentations) != 1 {
		t.Fatalf("presentations = %#v, want one forked lineage", presentations)
	}
	resolved := SortForkHeads(ResolveCanonicalHeads(lineage, edges))
	if !reflect.DeepEqual(presentations[0].Nodes, resolved) {
		t.Fatalf("fork heads %#v disagree with resolved canonical heads %#v", presentations[0].Nodes, resolved)
	}
	if want := []NodeRef{headA, headB}; !reflect.DeepEqual(resolved, want) {
		t.Fatalf("resolved heads = %#v, want the two competing superseders %#v", resolved, want)
	}

	// A lineage with a single head is not a fork, and resolves to one head.
	single := []ClassedSemanticEdge{forkHeadsTestEdge(headA, lineage, base, false)}
	if got := PresentSupersessionForkHeads(single); len(got) != 0 {
		t.Fatalf("unforked lineage presented as a fork: %#v", got)
	}
	if got := ResolveCanonicalHeads(lineage, single); len(got) != 1 || got[0] != headA {
		t.Fatalf("unforked lineage resolved to %#v, want exactly %#v", got, headA)
	}
}
