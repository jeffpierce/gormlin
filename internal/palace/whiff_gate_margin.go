// ported from gormlin-app internal/palace/whiff_gate_margin.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; pure over a WhiffCandidate slice's scores.
// divergences: R47 whiff admission belongs to palace-tool-face; recall
// consumes candidates. R11 floors are contract constants in v1, as recall's
// are — this stage reads WhiffAdmissionThreshold(), which whiff_contract.go
// now returns as a fixed constant instead of the quarry's mutable
// AutoLinkThreshold; see that file for the constant's provenance.
// R63 THE MARGIN IS PER ARM (prime, 2026-09-22). The quarry had one score scale,
// so one best/second-best pair described its whole cohort. Since R55 one Score
// field carries TWO scales — a dense cosine at or below 1.0, and a lexical score
// gate-normalised over its own floor and unbounded above — so a cross-arm
// best-minus-second-best subtracts two different units and the lexical candidate
// wins a comparison it was never entered in. This stage therefore snapshots one
// best/second-best pair PER ARM and compares only within an arm. No cross-arm
// margin exists in v1.
package palace

import (
	"math"
	"sort"
)

const whiffMarginStageName = "ambiguous_margin"

// whiffMarginArm is one arm's own score snapshot. A non-finite score is recorded
// against the arm that produced it and fails that arm closed, not the cohort:
// a NaN in the dense arm is not evidence about the lexical arm's separation.
type whiffMarginArm struct {
	bestScore       float64
	secondBestScore float64
	hasBest         bool
	hasSecond       bool
	invalidScore    bool
}

// WhiffMarginStage is the quality gate for the leading candidate OF EACH ARM in
// a candidate set. It snapshots each arm's two highest finite scores at
// construction time; Evaluate must be called with the candidate that the caller
// intends to render.
//
// A candidate must clear the live whiff admission bar, and it must beat the
// runner-up ON ITS OWN ARM by at least that same bar. Reusing the live bar gives
// the margin rule an explicit, operator-tunable meaning without introducing a
// second hardcoded score floor. With no runner-up on that arm, there is no
// score-based ambiguity; the admission bar still applies.
//
// Consequence, stated rather than hidden: a cohort holding a clear dense leader
// and a clear lexical leader now admits BOTH, where before R63 the lexical
// candidate's larger normalised number suppressed the dense one as the "runner
// up". The pack stage (whiff_token_pack.go) remains the only enforcer of
// WhiffMaxHits, so the result is at most WhiffMaxHits hits either way.
type WhiffMarginStage struct {
	arms map[WhiffArm]*whiffMarginArm
}

var _ WhiffStage = WhiffMarginStage{}

// NewWhiffMarginStage snapshots the per-arm scores used by the margin gate. The
// input may be in any order; the stage derives each arm's best and second-best
// score rather than trusting retrieval order. A candidate whose Arm is empty is
// its own bucket: an unobserved arm is not silently merged into a named one.
func NewWhiffMarginStage(candidates []WhiffCandidate) *WhiffMarginStage {
	byArm := make(map[WhiffArm][]float64, 4)
	invalid := make(map[WhiffArm]bool, 4)
	for _, candidate := range candidates {
		if !whiffMarginFinite(candidate.Score) {
			invalid[candidate.Arm] = true
			continue
		}
		byArm[candidate.Arm] = append(byArm[candidate.Arm], candidate.Score)
	}

	stage := &WhiffMarginStage{arms: make(map[WhiffArm]*whiffMarginArm, len(byArm)+len(invalid))}
	for arm := range invalid {
		stage.arms[arm] = &whiffMarginArm{invalidScore: true}
	}
	for arm, scores := range byArm {
		sort.Float64s(scores)
		snapshot := stage.arms[arm]
		if snapshot == nil {
			snapshot = &whiffMarginArm{}
			stage.arms[arm] = snapshot
		}
		snapshot.bestScore = scores[len(scores)-1]
		snapshot.hasBest = true
		if len(scores) > 1 {
			snapshot.secondBestScore = scores[len(scores)-2]
			snapshot.hasSecond = true
		}
	}
	return stage
}

// Name identifies this stage in decision receipts.
func (WhiffMarginStage) Name() string { return whiffMarginStageName }

// Evaluate admits only the leading candidate of its own arm, and only when its
// separation from that arm's runner-up clears the live admission bar. A
// non-leading candidate on the same arm is never admitted by this stage. Its
// ambiguous-margin decision is deliberate: this stage has no independent reason
// code for "not the winner", and a caller should render only an admitted leading
// candidate.
func (s WhiffMarginStage) Evaluate(c *WhiffCandidate) WhiffDecision {
	threshold := WhiffAdmissionThreshold()
	decision := WhiffDecision{
		Stage:   s.Name(),
		Reason:  WhiffReasonBelowThreshold,
		Applied: threshold,
	}
	if c == nil || !whiffMarginFinite(threshold) || !whiffMarginFinite(c.Score) ||
		c.Score < threshold {
		return decision
	}

	// A margin stage without a snapshot of this candidate's arm cannot know
	// whether another candidate on that arm is close behind. Failing closed here
	// is the safe zero-value behavior; callers should construct it with
	// NewWhiffMarginStage, and should pass the cohort this candidate came from.
	arm := s.arms[c.Arm]
	if arm == nil || !arm.hasBest || arm.invalidScore {
		decision.Reason = WhiffReasonAmbiguousMargin
		return decision
	}

	// The stage is a gate for each arm's best candidate, not a second admission
	// path for every candidate in the pool.
	if c.Score != arm.bestScore {
		decision.Reason = WhiffReasonAmbiguousMargin
		return decision
	}

	if arm.hasSecond {
		margin := arm.bestScore - arm.secondBestScore
		if !whiffMarginFinite(margin) || margin < threshold {
			decision.Reason = WhiffReasonAmbiguousMargin
			return decision
		}
	}

	decision.Admit = true
	decision.Reason = WhiffReasonAdmittedThreshold
	return decision
}

func whiffMarginFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
