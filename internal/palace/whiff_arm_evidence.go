// ported from the earlier implementation
// ported 2026-09-21
// Named split of whiff_pipeline.go at a function boundary for the
// 300-line file limit: this file carries THE ARM EVIDENCE — which arm of recall's
// gate admitted one candidate, the gate-normalised score every score-reading
// whiff stage then weighs, and the lexical arm's own match list.
// whiff_pipeline_gather.go carries the retrieval call that consumes it,
// whiff_pipeline_order.go the order. Same header, same seam adaptation and same
// divergences: see whiff_pipeline.go.
// divergences: whiff admission is recall's gate by EITHER arm — the earlier
// fail-closed branch in whiffCandidateScore, which returned a lexical-only
// candidate's score as 0 and silently suppressed it, is replaced by the arm's
// own gate-normalised score. The arm and its matched list are carried on the
// candidate so the face's provenance tag can name the arm.
//
// SUPERSEDED IN PART (2026-11-22, gormlin_bugs:54, Jeff's ruling "stronger
// lexer + logging"): the 2026-09-22 decision below that a lexical-only
// candidate is admitted with no further test no longer holds for AUTOMATIC
// whiffs. A lexical-only whiff candidate now needs 2+ distinct matched query
// terms or a match in 2+ fields; one term in one field needs the dense arm too
// (whiff_lexical_admission.go, applied in gather). This file still reports the
// arm and score unchanged, explicit palace recall's gate is unchanged, and the
// dense and anchor parts of the decision stand.
package palace

import "github.com/jeffpierce/gormlin/internal/seam"

// whiffArmEvidence reads one recall page item's per-arm evidence and reports
// WHICH arm admitted it, the score the whiff stages weigh, and — for the
// lexical arm — the match list that arm reported.
//
// ★ ADMISSION BY EITHER ARM, AND WHAT IT REPLACED.
//
// A whiff candidate is admitted only when its own arm evidence clears recall's
// gate, so the floor is that gate's and not a second number. That gate has TWO arms (recall_gate.go: dense
// cosine at or above 0.60, BM25F at or above 1.0, plus the exact anchor), and
// an earlier owner read the single-floor sentence as a cosine floor only. The
// consequence was recorded and reported rather than decided: a candidate the
// gate had accepted by passed_bm25f_floor carried no cosine, so it scored 0
// here and every later stage suppressed it, whatever its lexical evidence.
//
// The decision (2026-09-22): a candidate that cleared the gate by the BM25F
// floor IS admitted; there is no cosine test for it. (Lexical-only part
// superseded for automatic whiffs on 2026-11-22; see the file header.) Ordering uses the arm's
// own gate-normalised score (dense: cosine; lexical: bm25f / floor), no
// invented number. So:
//
//   - dense arm  -> the raw cosine, whose floor is RelevanceDenseFloor (0.60).
//   - lexical arm -> BM25FScore / RelevanceBM25FFloor, which is at or above 1.0
//     for exactly the candidates the gate accepted on that arm, and therefore
//     also at or above the 0.60 the pack stage applies. The division is the
//     gate's own floor, not a calibration this file invented.
//   - anchor -> the anchor is admitted WITHOUT a score by every stage in this
//     family (whiff_anchor_rescue.go admits it without reading one,
//     whiff_degraded.go records Applied=0 for it, whiff_token_pack.go admits it
//     in a branch that never reads Score), so no number is minted for it. It
//     keeps whichever scored arm's evidence also cleared the gate, and 0 when
//     none did, which is what an anchor-only candidate has always carried here.
//
// ★ ONE NUMBER, TWO SCALES. A dense score is bounded by 1.0
// and a gate-normalised lexical score is not bounded above, so in a cohort
// holding both, the lexical candidate used to be the margin gate's leader
// whatever the dense evidence said, and the dense candidate was suppressed as its
// "runner up" — a comparison between two units. The alternative, a second
// calibrated number, is forbidden, so the
// consequence was recorded rather than papered over with a scale factor.
//
// It is closed at the comparison instead of at the number (2026-09-22): the
// margin comparison in whiff_gate_margin.go compares candidates within the
// same arm only and no cross-arm margin exists in v1, and rendering is
// arm-sorted (dense, lexical, anchor) then score within arm. So these two values are never
// subtracted from one another any more; each is compared only against another
// value of its own arm. Nothing about the scores this file reports changed.
//
// Precedence is the GATE'S OWN, not a new classification: DecideRelevance
// (recall_gate.go) tests anchor, then dense, then lexical, and returns on the
// first that accepts. The same order is applied here, so the arm this reports
// is the arm the gate actually accepted by.
func whiffArmEvidence(item seam.PalaceRecallItem) (WhiffArm, float64, []string) {
	evidence := item.Evidence
	if evidence == nil {
		// Genuinely unobserved: recall published no per-arm evidence for this
		// item. This is the one state the face renders as unknown, and the
		// score stays 0 so no stage weighs a number nobody reported.
		return "", 0, nil
	}

	dense, denseCleared := whiffDenseArmScore(*evidence)
	lexical, lexicalCleared, fields := whiffLexicalArmScore(*evidence)

	if evidence.AnchorKind != "" {
		// The anchor arm carries no score of its own. Report the strongest
		// evidence that did clear a floor, in the gate's precedence, so an
		// anchor that ALSO cleared dense keeps exactly the score it carried
		// before arm-based admission, and an anchor-only candidate keeps 0.
		switch {
		case denseCleared:
			return WhiffArmAnchor, dense, nil
		case lexicalCleared:
			return WhiffArmAnchor, lexical, fields
		default:
			return WhiffArmAnchor, 0, nil
		}
	}
	if denseCleared {
		return WhiffArmDense, dense, nil
	}
	if lexicalCleared {
		return WhiffArmLexical, lexical, fields
	}
	// Evidence was present but no arm's value clears a floor. Recall's own gate
	// should not have published this item at all, so the honest report is the
	// arm nobody can name and a score no stage will admit — not a promotion to
	// whichever number happened to be non-zero.
	return "", 0, nil
}

// whiffDenseArmScore reports the dense arm's gate-normalised score, which is
// the raw cosine itself: RelevanceDenseFloor is already a cosine floor, so
// dividing by it would restate the floor in a second scale. relevanceAtLeast is
// recall's own floor comparison, reused rather than re-expressed, so the NaN and
// infinity rule is stated once (recall_gate.go).
func whiffDenseArmScore(evidence seam.PalaceRecallEvidence) (float64, bool) {
	if !relevanceAtLeast(evidence.DenseRawCosine, RelevanceDenseFloor) {
		return 0, false
	}
	return evidence.DenseRawCosine, true
}

// whiffLexicalArmScore reports the lexical arm's gate-normalised score,
// BM25FScore over the arm's own floor, plus the match list that arm
// reported.
//
// ★ MATCHED FIELDS, NOT QUERY TERMS. The hit's list is filled from
// seam.PalaceRecallEvidence. The only list that seam type carries is
// BM25FMatchedFields — the FIELDS the lexical arm matched in (subject,
// content, tags), not the terms — so no term list is invented.
//
// The name was wrong, not the observation (2026-09-22): the wire field is
// MatchedFields, meaning the fields the lexical arm matched
// (BM25FMatchedFields), not "MatchedTerms". The candidate and the rendered hit therefore carry
// MatchedFields, filled verbatim from the one list recall publishes. A real
// per-term list stays a LATER RECALL AMENDMENT, listed as one: it needs a new
// field on seam.PalaceRecallEvidence and a lexical arm that reports per-term
// hits, neither of which this file may mint. (2026-11-22: recall now carries
// the distinct matched terms in-process as BM25FMatchedTerms, json:"-", read
// only by the whiff admission rule; the wire and MatchedFields are unchanged.)
func whiffLexicalArmScore(evidence seam.PalaceRecallEvidence) (float64, bool, []string) {
	if !relevanceAtLeast(evidence.BM25FScore, RelevanceBM25FFloor) {
		return 0, false, nil
	}
	score := evidence.BM25FScore / RelevanceBM25FFloor
	if len(evidence.BM25FMatchedFields) == 0 {
		return score, true, nil
	}
	// Copied: the page item is the caller's, and a rendered hit must not alias a
	// slice the recall page still owns.
	fields := make([]string, len(evidence.BM25FMatchedFields))
	copy(fields, evidence.BM25FMatchedFields)
	return score, true, fields
}
