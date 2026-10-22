// ported from gormlin-app internal/palace/whiff_anchor_margin_contract_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none beyond the threshold-mutation removal below.
// divergences: R11 relevance floors are contract constants in v1. The
// quarry mutated the package-level AutoLinkThreshold var to move the floor
// around three different values per test; this port instead reads the one
// live WhiffAdmissionThreshold() and builds each fixture's scores relative
// to it, which exercises the same relative-to-the-live-floor assertions
// without a knob this port does not carry.
package palace

import "testing"

// TestWhiff_RareIdentifierCanFireExactAnchor pins the independent
// qualification path for a rare identifier. An exact anchor must be able to
// surface a useful pointer even when its fused score is below the live
// admission floor.
func TestWhiff_RareIdentifierCanFireExactAnchor(t *testing.T) {
	threshold := WhiffAdmissionThreshold()
	belowFloor := threshold / 6

	candidate := &WhiffCandidate{
		Database:    "whiff-anchor-contract",
		MemoryID:    101,
		Subject:     "ERR_GORMLIN_RARE_7F31 rollback receipt",
		Body:        "The rare identifier is the independent retrieval signal.",
		Score:       belowFloor,
		ExactAnchor: true,
	}
	if candidate.Score >= threshold {
		t.Fatalf("fixture score = %v, want below live admission threshold %v", candidate.Score, threshold)
	}

	decision := (ExactAnchorRescueStage{}).Evaluate(candidate)
	if !decision.Admit {
		t.Fatalf("exact-anchor decision = %+v, want admitted below score floor", decision)
	}
	if decision.Reason != WhiffReasonAdmittedExactAnchor {
		t.Fatalf("exact-anchor reason = %q, want %q", decision.Reason, WhiffReasonAdmittedExactAnchor)
	}
	if decision.Applied != threshold {
		t.Fatalf("exact-anchor Applied = %v, want live threshold %v", decision.Applied, threshold)
	}
}

// TestWhiff_AmbiguousTopCandidatesReturnNothing pins the highest-risk false
// positive: two candidates that both clear the admission floor but are too
// close to distinguish must produce no whiff. The paired control changes
// only the leading candidate's score, widening the margin enough for that
// same candidate to fire while the runner-up remains suppressed.
func TestWhiff_AmbiguousTopCandidatesReturnNothing(t *testing.T) {
	threshold := WhiffAdmissionThreshold()

	runnerUp := WhiffCandidate{
		Database: "whiff-margin-contract",
		MemoryID: 202,
		Subject:  "runner-up candidate",
		Body:     "The runner-up is independently above the admission floor.",
		Score:    threshold,
	}
	top := WhiffCandidate{
		Database: "whiff-margin-contract",
		MemoryID: 201,
		Subject:  "top candidate with an ambiguous margin",
		Body:     "The top candidate is only barely ahead.",
		Score:    threshold + threshold*0.01,
	}

	if top.Score < threshold || runnerUp.Score < threshold {
		t.Fatalf("ambiguous fixture scores = (%v, %v), want both at or above threshold %v", top.Score, runnerUp.Score, threshold)
	}
	ambiguous := NewWhiffMarginStage([]WhiffCandidate{runnerUp, top})
	for _, test := range []struct {
		name      string
		candidate *WhiffCandidate
	}{
		{name: "top", candidate: &top},
		{name: "runner", candidate: &runnerUp},
	} {
		decision := ambiguous.Evaluate(test.candidate)
		if decision.Admit {
			t.Fatalf("ambiguous %s decision = %+v, want no candidate admitted", test.name, decision)
		}
		if decision.Reason != WhiffReasonAmbiguousMargin {
			t.Fatalf("ambiguous %s reason = %q, want %q", test.name, decision.Reason, WhiffReasonAmbiguousMargin)
		}
	}

	// Paired positive control: the only load-bearing change is top.Score. The
	// candidate identities, runner-up, and every other field remain
	// unchanged.
	separatedTop := top
	separatedTop.Score = runnerUp.Score + threshold + threshold*0.01
	separated := NewWhiffMarginStage([]WhiffCandidate{runnerUp, separatedTop})
	positive := separated.Evaluate(&separatedTop)
	if !positive.Admit {
		t.Fatalf("separated top positive control = %+v, want admitted", positive)
	}
	if positive.Reason != WhiffReasonAdmittedThreshold {
		t.Fatalf("separated top positive-control reason = %q, want %q", positive.Reason, WhiffReasonAdmittedThreshold)
	}
	if runnerDecision := separated.Evaluate(&runnerUp); runnerDecision.Admit {
		t.Fatalf("separated runner-up positive-control decision = %+v, want suppressed", runnerDecision)
	}
}

// TestWhiff_GenericRelatesToExpansionDisabledByDefault pins the boundary
// between an independently anchored memory and a generic related
// candidate. With the default expansion path off, a generic below-threshold
// candidate cannot borrow the exact-anchor rescue. The paired control
// changes only the candidate's ExactAnchor signal and must fire at the same
// score.
func TestWhiff_GenericRelatesToExpansionDisabledByDefault(t *testing.T) {
	threshold := WhiffAdmissionThreshold()

	generic := &WhiffCandidate{
		Database: "whiff-anchor-contract",
		MemoryID: 303,
		Subject:  "generic relates_to neighbor",
		Body:     "A generic related memory is not an exact identifier anchor.",
		Score:    threshold - threshold*0.01,
	}
	if generic.Score >= threshold {
		t.Fatalf("generic fixture score = %v, want below threshold %v", generic.Score, threshold)
	}

	stage := ExactAnchorRescueStage{}
	noWhiff := stage.Evaluate(generic)
	if noWhiff.Admit {
		t.Fatalf("generic related candidate = %+v, want suppressed while expansion is disabled", noWhiff)
	}
	if noWhiff.Reason != WhiffReasonBelowThreshold {
		t.Fatalf("generic related reason = %q, want %q", noWhiff.Reason, WhiffReasonBelowThreshold)
	}

	// Paired positive control: only ExactAnchor changes; score, identity, and
	// the generic candidate's text remain identical.
	anchored := *generic
	anchored.ExactAnchor = true
	positive := stage.Evaluate(&anchored)
	if !positive.Admit {
		t.Fatalf("exact-anchor positive control = %+v, want admitted at the same low score", positive)
	}
	if positive.Reason != WhiffReasonAdmittedExactAnchor {
		t.Fatalf("exact-anchor positive-control reason = %q, want %q", positive.Reason, WhiffReasonAdmittedExactAnchor)
	}
}
