// ported from gormlin-app internal/palace/whiff_degraded.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; pure over WhiffCandidate and WhiffObservation.
// divergences: R47 whiff admission belongs to palace-tool-face; recall
// consumes candidates.
package palace

// whiffDegradedStageName is deliberately short and stable: it is copied
// into every WhiffDecision produced by this gate and is part of the
// observation that callers can inspect after the stage runs.
const whiffDegradedStageName = "degraded"

// WhiffDegradedStage is the fail-closed gate used when semantic retrieval
// is unavailable for the current whiff. The caller installs it only for
// that degraded observation; it must not be treated as the healthy
// semantic gate.
//
// Exact anchors are the one independent signal that remains trustworthy
// when an embedding is absent. Every other candidate is suppressed,
// regardless of its lexical score. In particular, this stage does not turn
// an embedding timeout into an outage: the caller decides that the
// embedder is unavailable before selecting this stage.
type WhiffDegradedStage struct {
	Observation *WhiffObservation
}

var _ WhiffStage = WhiffDegradedStage{}

// NewWhiffDegradedStage constructs the fail-closed stage. Passing an
// observation is optional for callers that only need decisions; when
// present, the observation is marked degraded immediately and again at
// evaluation time so the marker survives even when every candidate is
// suppressed.
func NewWhiffDegradedStage(observations ...*WhiffObservation) *WhiffDegradedStage {
	var observation *WhiffObservation
	if len(observations) > 0 {
		observation = observations[0]
	}
	stage := &WhiffDegradedStage{Observation: observation}
	stage.markDegraded()
	return stage
}

// Name identifies the stage in observation receipts.
func (WhiffDegradedStage) Name() string { return whiffDegradedStageName }

// Evaluate admits only a candidate independently qualified by an exact
// identifier anchor. Broad retrieval is never rescued by a high score
// while degraded. The admission threshold is still recorded on suppressed
// decisions so receipts follow the live calibration rather than a copied
// numeric constant.
func (s WhiffDegradedStage) Evaluate(c *WhiffCandidate) WhiffDecision {
	s.markDegraded()

	decision := WhiffDecision{
		Stage:  s.Name(),
		Admit:  false,
		Reason: WhiffReasonDegradedFailClosed,
		// This is the threshold the broad-retrieval path would have had to
		// clear. Exact anchors bypass it because their qualification is
		// independent of embedding score.
		Applied: WhiffAdmissionThreshold(),
	}
	if c != nil && c.ExactAnchor {
		decision.Admit = true
		decision.Reason = WhiffReasonAdmittedExactAnchor
		decision.Applied = 0
	}
	return decision
}

func (s WhiffDegradedStage) markDegraded() {
	if s.Observation != nil {
		s.Observation.Degraded = true
	}
}
