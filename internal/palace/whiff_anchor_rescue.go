// ported from gormlin-app internal/palace/whiff_anchor_rescue.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; pure over WhiffCandidate.
// divergences: R47 whiff admission belongs to palace-tool-face; recall
// consumes candidates.
package palace

const whiffExactAnchorRescueStageName = "exact_anchor_rescue"

// ExactAnchorRescueStage is the whiff admission gate. Exact-anchor evidence
// is independently sufficient, so it is checked before the score floor. A
// candidate reached only by broad retrieval still has to clear the live
// admission threshold.
type ExactAnchorRescueStage struct{}

var _ WhiffStage = ExactAnchorRescueStage{}

// Name identifies this stage in decision receipts.
func (ExactAnchorRescueStage) Name() string {
	return whiffExactAnchorRescueStageName
}

// Evaluate admits exact-anchor candidates without borrowing evidence from a
// neighbour or consulting their score. Non-anchor candidates use the
// ordinary score floor, preserving the broad-retrieval admission path.
func (s ExactAnchorRescueStage) Evaluate(c *WhiffCandidate) WhiffDecision {
	threshold := WhiffAdmissionThreshold()
	decision := WhiffDecision{
		Stage:   s.Name(),
		Reason:  WhiffReasonBelowThreshold,
		Applied: threshold,
	}
	if c == nil {
		return decision
	}
	if c.ExactAnchor {
		decision.Admit = true
		decision.Reason = WhiffReasonAdmittedExactAnchor
		return decision
	}
	if c.Score >= threshold {
		decision.Admit = true
		decision.Reason = WhiffReasonAdmittedThreshold
	}
	return decision
}
