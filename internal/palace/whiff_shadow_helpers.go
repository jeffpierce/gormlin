// ported from gormlin-app internal/palace/whiff_shadow.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the shadow recorder and its one-shot entry points were
// removed as unreachable; only the fallback pack stage remains, because it
// implements WhiffStage.
package palace

// shadowWhiffPackStageName matches the render-boundary stage used by the
// live packer.
const shadowWhiffPackStageName = "whiff_pack"

// shadowWhiffPackStage is the observer's fallback render boundary. It
// mirrors the contract's exact-anchor/threshold admission and records
// quota overflow instead of silently slicing the qualified stream.
type shadowWhiffPackStage struct {
	admitted int
}

var _ WhiffStage = (*shadowWhiffPackStage)(nil)

func (*shadowWhiffPackStage) Name() string { return shadowWhiffPackStageName }

func (s *shadowWhiffPackStage) Evaluate(candidate *WhiffCandidate) WhiffDecision {
	threshold := WhiffAdmissionThreshold()
	decision := WhiffDecision{
		Stage:   shadowWhiffPackStageName,
		Applied: threshold,
		Reason:  WhiffReasonBelowThreshold,
	}
	if candidate == nil {
		return decision
	}

	switch {
	case candidate.ExactAnchor:
		decision.Admit = true
		decision.Reason = WhiffReasonAdmittedExactAnchor
	case candidate.Score >= threshold:
		decision.Admit = true
		decision.Reason = WhiffReasonAdmittedThreshold
	default:
		return decision
	}
	if s == nil || s.admitted >= WhiffMaxHits {
		decision.Admit = false
		decision.Reason = WhiffReasonOverQuota
		return decision
	}
	s.admitted++
	return decision
}
