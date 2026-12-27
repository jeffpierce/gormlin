package palace

import (
	"context"
	"reflect"
	"testing"
)

// TestExpandIndexAnswersLikeAColdCallAndFollowsTheDatabase: the held index
// answers exactly what a service with nothing held answers, before and after a
// link changes the saved state (gormlin_bugs:589).
func TestExpandIndexAnswersLikeAColdCallAndFollowsTheDatabase(t *testing.T) {
	f := newGraphContextFixture(t)
	a, b, c, d := f.memory("alpha"), f.memory("beta"), f.memory("gamma"), f.memory("delta")
	f.link(a, b)
	f.link(b, c)
	ctx := context.Background()
	held := NewGraphContextService(f.store, nil)
	expand := func(svc *GraphContextService) GraphExpandResult {
		t.Helper()
		res, err := svc.Expand(ctx, "main", []int64{a}, AuthorityIntentCurrent, 8, 64)
		if err != nil {
			t.Fatalf("Expand: %v", err)
		}
		return res
	}
	first, second := expand(held), expand(held)
	if !sameExpand(first, second) {
		t.Fatalf("a second call at the same state answered differently:\n%+v\n%+v", first, second)
	}
	if cold := expand(NewGraphContextService(f.store, nil)); !sameExpand(first, cold) {
		t.Fatalf("held and cold answers differ:\n%+v\n%+v", first, cold)
	}
	before := len(first.Walk.Nodes)
	if before == 0 {
		t.Fatal("the walk from alpha reached nothing")
	}
	f.link(a, d)
	after := expand(held)
	if got := len(after.Walk.Nodes); got != before+1 {
		t.Fatalf("walk after a new link reached %d nodes, want %d: the held index went stale", got, before+1)
	}
	if cold := expand(NewGraphContextService(f.store, nil)); !sameExpand(after, cold) {
		t.Fatalf("held and cold answers differ after the link:\n%+v\n%+v", after, cold)
	}
}

// sameExpand compares what the walk decided: the paths, the counts and the state read.
func sameExpand(a, b GraphExpandResult) bool {
	return reflect.DeepEqual(a.Walk, b.Walk) && reflect.DeepEqual(a.ClassCounts, b.ClassCounts) &&
		a.LiftRefused == b.LiftRefused && a.SkippedArchived == b.SkippedArchived && a.SimilarityState == b.SimilarityState &&
		a.GenerationDigest == b.GenerationDigest && len(a.Receipts) == len(b.Receipts) && len(a.ReceiptCauses) == len(b.ReceiptCauses)
}
