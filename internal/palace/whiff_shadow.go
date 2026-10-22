// ported from gormlin-app internal/palace/whiff_shadow.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split across whiff_shadow.go (WhiffShadowInput,
// WhiffShadowRecorder, Observe) and whiff_shadow_helpers.go (one-shot entry
// points, segment flattening, the fallback pack stage, small helpers) for
// the 300-line bound. Both parts carry this same header. Otherwise: none;
// pure over WhiffStage/WhiffCandidate.
// divergences: R47 whiff admission belongs to palace-tool-face; recall
// consumes candidates. Shadow evaluation stays off by default and is
// selected through the debug module, never a source edit.
package palace

const (
	shadowWhiffPromptEligibilityStageName = "prompt_eligibility"

	// shadowWhiffPackStageName matches the render-boundary stage used by the
	// live packer. A shadow observer adds the same boundary when a caller has
	// not supplied one, so a qualified hit can never disappear at the quota
	// without a corresponding over-quota decision.
	shadowWhiffPackStageName = "whiff_pack"

	// A pointer carries a bounded body context, not the whole memory. The
	// hit quota, rather than this presentation bound, is the contract's
	// result limit.
	shadowWhiffSnippetMaxRunes = 280
)

// WhiffShadowInput is the immutable input envelope for one shadow
// evaluation. Candidates are expected in retrieval order; PromptSegments is
// its denominator.
type WhiffShadowInput struct {
	PromptSegments int
	Candidates     []WhiffCandidate
	Stages         []WhiffStage
	Degraded       bool
}

// WhiffShadowRecorder evaluates stages and returns an observation without
// calling an injection boundary. Stateful stages are retained by
// reference.
type WhiffShadowRecorder struct {
	stages []WhiffStage
}

// NewWhiffShadowRecorder constructs a recorder with optional default
// stages. Input-specific stages supplied to Observe take precedence.
func NewWhiffShadowRecorder(stages ...WhiffStage) *WhiffShadowRecorder {
	return &WhiffShadowRecorder{
		stages: append([]WhiffStage(nil), stages...),
	}
}

// Observe records the candidate-by-candidate decisions for one prompt. A
// candidate is renderable only when every stage it reaches explicitly
// admits it. The prompt-eligibility stage is evaluated once with a nil
// candidate, because it gates retrieval before a candidate exists. For
// candidate stages, evaluation stops at the first suppression: later
// stages did not run and must not be represented as if they had. The
// decision slice is deterministic: prompt-gate decisions first, then
// candidate-major decisions in supplied order, followed by the
// observer-added pack boundary when the caller did not supply one.
func (r *WhiffShadowRecorder) Observe(input WhiffShadowInput) WhiffObservation {
	stages := input.Stages
	if stages == nil && r != nil {
		stages = r.stages
	}
	stages = append([]WhiffStage(nil), stages...)

	observation := WhiffObservation{
		PromptSegments: input.PromptSegments,
		Considered:     len(input.Candidates),
		Decisions:      make([]WhiffDecision, 0),
		Payload: WhiffPayload{
			Hits: make([]WhiffRenderedHit, 0, len(input.Candidates)),
		},
		Degraded: input.Degraded,
	}
	if observation.PromptSegments < 0 {
		observation.PromptSegments = 0
	}

	// A degraded marker must survive the common zero-candidate case. The
	// degraded stage normally marks an observation through its constructor,
	// but this observer owns the observation and therefore also records it
	// from the stage receipt itself.
	hasPackStage := false
	promptAdmitted := true
	candidateStages := make([]WhiffStage, 0, len(stages))
	for _, stage := range stages {
		if stage == nil {
			continue
		}
		name := stage.Name()
		if name == shadowWhiffPackStageName {
			hasPackStage = true
		}
		if whiffShadowDegradedStage(name) {
			observation.Degraded = true
		}
		if name == shadowWhiffPromptEligibilityStageName {
			decision := stage.Evaluate(nil)
			if decision.Stage == "" {
				decision.Stage = name
			}
			observation.Decisions = append(observation.Decisions, decision)
			if whiffShadowDegradedDecision(decision) {
				observation.Degraded = true
			}
			if !decision.Admit {
				promptAdmitted = false
			}
			continue
		}
		candidateStages = append(candidateStages, stage)
	}
	if !promptAdmitted {
		return observation
	}
	stages = candidateStages
	if !hasPackStage {
		stages = append(stages, &shadowWhiffPackStage{})
	}

	type admittedCandidate struct {
		candidate WhiffCandidate
		reason    WhiffReason
	}
	admitted := make([]admittedCandidate, 0, len(input.Candidates))

	for i := range input.Candidates {
		candidate := input.Candidates[i]
		candidateAdmitted := true
		admittedBy := WhiffReason("")

		for _, stage := range stages {
			if stage == nil {
				continue
			}
			decision := stage.Evaluate(&candidate)
			if decision.Stage == "" {
				// The contract asks every decision to identify its stage. Fill
				// only a missing label; do not rewrite a stage's receipt.
				decision.Stage = stage.Name()
			}
			observation.Decisions = append(observation.Decisions, decision)
			if whiffShadowDegradedDecision(decision) {
				observation.Degraded = true
			}
			if decision.Admit && whiffShadowAdmissionReason(decision.Reason) {
				admittedBy = decision.Reason
			}
			if decision.Admit {
				continue
			}

			candidateAdmitted = false
			if decision.Reason == WhiffReasonOverQuota {
				observation.Payload.Truncated = true
				observation.Payload.TruncatedCount++
			}
			break
		}
		if !candidateAdmitted {
			continue
		}

		// A structural stage may explicitly admit without owning an
		// admission reason. Recover the reason only from the candidate's
		// independent qualification; otherwise leave AdmittedBy empty rather
		// than inventing provenance for a custom stage.
		if admittedBy == "" {
			admittedBy = whiffShadowCandidateAdmissionReason(&candidate)
		}
		admitted = append(admitted, admittedCandidate{candidate: candidate, reason: admittedBy})
	}

	for _, item := range admitted {
		if len(observation.Payload.Hits) >= WhiffMaxHits {
			observation.Payload.Truncated = true
			observation.Payload.TruncatedCount++
			continue
		}
		candidate := item.candidate
		observation.Payload.Hits = append(observation.Payload.Hits, WhiffRenderedHit{
			Database:   candidate.Database,
			MemoryID:   candidate.MemoryID,
			Subject:    candidate.Subject,
			Snippet:    shadowWhiffSnippet(candidate.Body),
			Score:      candidate.Score,
			AdmittedBy: item.reason,
			// Same provenance the live pack carries (R57). The observer must not
			// render an unknown arm for a candidate whose arm it was handed, or a
			// shadow run would disagree with the live run about what was observed.
			Arm:           candidate.Arm,
			MatchedFields: candidate.MatchedFields,
		})
	}
	observation.Payload.GraphWalkInvite = len(observation.Payload.Hits) > 0
	return observation
}

// ObserveWhiff, ObserveWhiffSegments, ObserveSegments, the flattening
// helper, shadowWhiffPackStage and the remaining small helpers live in
// whiff_shadow_helpers.go, split out for the 300-line bound.
