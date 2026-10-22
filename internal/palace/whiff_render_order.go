package palace

// whiff_render_order.go — W-native; no quarry provenance. The quarry had no
// rendering-order rule for whiffs: it rendered in retrieval order, with one score
// scale and no arm on the hit at all. Reference only, for the analogue that does
// exist: quarry internal/mcp/server/whiff.go:1 rendered MemoryWhiff values in the
// order its Recaller returned them, and carried no ordering of its own; none of
// that logic is carried here.
//
// This file is ruling 63's second half (prime, 2026-09-22): "Rendering order:
// arm-sorted (dense, lexical, anchor) then score within arm."
//
// ★ WHY THE ORDER IS ARM-MAJOR AND NOT SCORE-MAJOR. Since R55 one Score field
// carries two scales — a dense cosine bounded by 1.0, a lexical score normalised
// over its own floor and unbounded above — so sorting the whole list by Score
// interleaves two units and puts every lexical hit above every dense hit as an
// artifact of the normalisation, not of relevance. Sorting arm-major keeps every
// comparison inside one scale, which is the only place a comparison means
// anything. The anchor arm carries no score of its own (whiff_arm_evidence.go),
// so it sorts last among the named arms rather than being ranked on a number it
// never reported.
//
// ★ WHAT THIS IS NOT. This orders what is RENDERED. It does not re-rank
// admission: the pack stage's quota (whiff_token_pack.go, the only enforcer of
// WhiffMaxHits) is applied over the candidate stream in admission order, and its
// per-candidate receipts come from that same order, so reordering before the pack
// would change WHICH candidates hold the quota and would need the pack leaf's
// owner. Ordering after admission changes the order a reader sees and nothing
// else.

import "sort"

// whiffArmRenderRank is the ruled arm order: dense, lexical, anchor, then the
// unobserved arm. An empty arm sorts last because it is the one hit whose
// provenance the face renders as unknown, and a known arm is the more useful
// line to read first.
func whiffArmRenderRank(arm WhiffArm) int {
	switch arm {
	case WhiffArmDense:
		return 0
	case WhiffArmLexical:
		return 1
	case WhiffArmAnchor:
		return 2
	default:
		return 3
	}
}

// OrderWhiffHits returns the hits in the ruled rendering order: arm-major in
// (dense, lexical, anchor, unknown) order, then descending score within one arm.
//
// It returns a NEW slice and never reorders the caller's: the payload a pipeline
// or shadow run published is that run's own record of what it admitted, in the
// order it admitted, and a renderer must not rewrite it. The sort is stable, so
// two hits on one arm with the same score keep the relative order the pipeline
// gave them rather than swapping between two renders of one payload. A nil or
// single-hit input is returned as-is.
func OrderWhiffHits(hits []WhiffRenderedHit) []WhiffRenderedHit {
	if len(hits) < 2 {
		return hits
	}
	ordered := make([]WhiffRenderedHit, len(hits))
	copy(ordered, hits)
	sort.SliceStable(ordered, func(i, j int) bool {
		left, right := whiffArmRenderRank(ordered[i].Arm), whiffArmRenderRank(ordered[j].Arm)
		if left != right {
			return left < right
		}
		// Within one arm the two numbers are the same unit, so the comparison is
		// meaningful. A non-finite score cannot order anything, so it keeps its
		// incoming position instead of being sorted on a value nobody can compare;
		// SliceStable plus a false-both-ways comparison is what holds it there.
		li, rj := ordered[i].Score, ordered[j].Score
		if !whiffMarginFinite(li) || !whiffMarginFinite(rj) {
			return false
		}
		return li > rj
	})
	return ordered
}
