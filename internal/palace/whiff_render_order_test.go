package palace

// whiff_render_order_test.go — Gormlin-native; nothing ported. The earlier implementation had no
// rendering-order rule to test. Targeted regression support for the rule
// that rendering order is arm-sorted (dense, lexical, anchor) then score within
// arm.

import (
	"math"
	"reflect"
	"testing"
)

func renderOrderIDs(hits []WhiffRenderedHit) []int64 {
	out := make([]int64, 0, len(hits))
	for _, hit := range hits {
		out = append(out, hit.MemoryID)
	}
	return out
}

// TestOrderWhiffHitsIsArmMajorThenScore is that rule. The input is deliberately
// in the order a score-major sort would produce — every lexical hit above every
// dense hit, because a gate-normalised lexical score is unbounded above while a
// dense cosine is not — so a score-major implementation cannot pass by accident.
func TestOrderWhiffHitsIsArmMajorThenScore(t *testing.T) {
	hits := []WhiffRenderedHit{
		{MemoryID: 10, Score: 4.0, Arm: WhiffArmLexical},
		{MemoryID: 11, Score: 2.0, Arm: WhiffArmLexical},
		{MemoryID: 20, Score: 0.99, Arm: WhiffArmDense},
		{MemoryID: 21, Score: 0.71, Arm: WhiffArmDense},
		{MemoryID: 30, Score: 0.0, Arm: WhiffArmAnchor},
		{MemoryID: 40, Score: 0.0, Arm: ""},
	}
	got := renderOrderIDs(OrderWhiffHits(hits))
	want := []int64{20, 21, 10, 11, 30, 40}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("render order = %v, want %v (dense, then lexical, then anchor, then the unobserved arm)", got, want)
	}

	// The caller's slice is the pipeline's own record of what it admitted, in the
	// order it admitted. Ordering a payload for rendering must not rewrite it.
	if first := hits[0]; first.MemoryID != 10 || first.Arm != WhiffArmLexical {
		t.Fatalf("OrderWhiffHits mutated its input: hits[0] = %+v", first)
	}
}

// TestOrderWhiffHitsIsStableWithinAnArm pins that two hits on one arm with the
// same score keep the order the pipeline gave them, so two renders of one payload
// cannot disagree.
func TestOrderWhiffHitsIsStableWithinAnArm(t *testing.T) {
	hits := []WhiffRenderedHit{
		{MemoryID: 3, Score: 0.80, Arm: WhiffArmDense},
		{MemoryID: 1, Score: 0.80, Arm: WhiffArmDense},
		{MemoryID: 2, Score: 0.80, Arm: WhiffArmDense},
	}
	want := []int64{3, 1, 2}
	for attempt := 0; attempt < 16; attempt++ {
		got := renderOrderIDs(OrderWhiffHits(hits))
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("attempt %d render order = %v, want the incoming order %v preserved", attempt, got, want)
		}
	}
}

// TestOrderWhiffHitsKeepsANonFiniteScoreInPlace records the one score this sort
// refuses to compare. A NaN orders nothing, so the hit holding one keeps its
// incoming position inside its arm instead of being ranked on a value no reader
// could check.
func TestOrderWhiffHitsKeepsANonFiniteScoreInPlace(t *testing.T) {
	hits := []WhiffRenderedHit{
		{MemoryID: 1, Score: math.NaN(), Arm: WhiffArmDense},
		{MemoryID: 2, Score: 0.95, Arm: WhiffArmDense},
		{MemoryID: 3, Score: 2.0, Arm: WhiffArmLexical},
	}
	got := renderOrderIDs(OrderWhiffHits(hits))
	want := []int64{1, 2, 3}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("render order = %v, want %v: the arm order still holds and the NaN hit does not move", got, want)
	}
}

// TestOrderWhiffHitsShortInputsAreReturnedAsIs keeps the cheap path honest: there
// is nothing to order, and nothing is copied.
func TestOrderWhiffHitsShortInputsAreReturnedAsIs(t *testing.T) {
	if got := OrderWhiffHits(nil); got != nil {
		t.Fatalf("nil input returned %v, want nil", got)
	}
	one := []WhiffRenderedHit{{MemoryID: 7, Score: 0.9, Arm: WhiffArmDense}}
	if got := OrderWhiffHits(one); len(got) != 1 || got[0].MemoryID != 7 {
		t.Fatalf("single-hit input returned %+v", got)
	}
}

// TestWhiffArmRenderRankCoversEveryDeclaredArm ties the order to the vocabulary
// whiff_contract.go declares, so a new arm cannot be added without a decision
// about where it renders.
func TestWhiffArmRenderRankCoversEveryDeclaredArm(t *testing.T) {
	ranks := map[WhiffArm]int{
		WhiffArmDense:   0,
		WhiffArmLexical: 1,
		WhiffArmAnchor:  2,
		"":              3,
	}
	for arm, want := range ranks {
		if got := whiffArmRenderRank(arm); got != want {
			t.Fatalf("whiffArmRenderRank(%q) = %d, want %d", arm, got, want)
		}
	}
	if got := whiffArmRenderRank("not-an-arm"); got != 3 {
		t.Fatalf("an unrecognised arm ranks %d, want the unobserved arm's rank 3", got)
	}
}
