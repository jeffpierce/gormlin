// ported from gormlin-app internal/palace/whiff_shadow.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split from whiff_shadow.go for the 300-line bound; this
// part carries the one-shot entry points, the segment-flattening helper,
// the observer's fallback pack stage and the remaining small helpers. See
// whiff_shadow.go's header for the full split rationale and divergences;
// this part has none of its own beyond the split itself.
package palace

import "strings"

// ObserveWhiff is the one-shot form; it emits no model-facing context.
func ObserveWhiff(input WhiffShadowInput) WhiffObservation {
	return (&WhiffShadowRecorder{}).Observe(input)
}

// ObserveWhiffSegments flattens already-segmented candidates and preserves
// empty segments in PromptSegments.
func ObserveWhiffSegments(segments [][]WhiffCandidate, stages ...WhiffStage) WhiffObservation {
	return ObserveWhiff(WhiffShadowInput{
		PromptSegments: len(segments),
		Candidates:     shadowWhiffFlattenSegments(segments),
		Stages:         stages,
	})
}

// ObserveSegments is the recorder form of ObserveWhiffSegments.
func (r *WhiffShadowRecorder) ObserveSegments(segments [][]WhiffCandidate, stages ...WhiffStage) WhiffObservation {
	return r.Observe(WhiffShadowInput{
		PromptSegments: len(segments),
		Candidates:     shadowWhiffFlattenSegments(segments),
		Stages:         stages,
	})
}

func shadowWhiffFlattenSegments(segments [][]WhiffCandidate) []WhiffCandidate {
	candidates := make([]WhiffCandidate, 0)
	for segmentIndex, segment := range segments {
		for _, candidate := range segment {
			candidate.SegmentIndex = segmentIndex
			candidates = append(candidates, candidate)
		}
	}
	return candidates
}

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

func whiffShadowAdmissionReason(reason WhiffReason) bool {
	return reason == WhiffReasonAdmittedThreshold || reason == WhiffReasonAdmittedExactAnchor
}

func whiffShadowCandidateAdmissionReason(candidate *WhiffCandidate) WhiffReason {
	if candidate == nil {
		return ""
	}
	if candidate.ExactAnchor {
		return WhiffReasonAdmittedExactAnchor
	}
	if candidate.Score >= WhiffAdmissionThreshold() {
		return WhiffReasonAdmittedThreshold
	}
	return ""
}

func whiffShadowDegradedStage(name string) bool {
	return strings.EqualFold(name, "degraded")
}

func whiffShadowDegradedDecision(decision WhiffDecision) bool {
	return whiffShadowDegradedStage(decision.Stage) || decision.Reason == WhiffReasonDegradedFailClosed
}

func shadowWhiffSnippet(body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}

	runes := []rune(body)
	if len(runes) <= shadowWhiffSnippetMaxRunes {
		return body
	}
	return strings.TrimRight(string(runes[:shadowWhiffSnippetMaxRunes]), " \t\r\n") + "…"
}
