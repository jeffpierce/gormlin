package palace

// whiff_gate_margin_test.go — W-native; no quarry provenance. The quarry's
// margin gate had one score scale and therefore no per-arm case to test; its
// cross-arm behavior is the behavior ruling 63 replaced. Reference only: the
// quarry's own margin fixtures live at quarry
// internal/palace/whiff_anchor_margin_contract_test.go:52, whose two-candidate
// ambiguity case is ported unchanged in this package's
// whiff_anchor_margin_contract_test.go and still passes — those candidates carry
// no arm, so they share one bucket.
//
// This file is the targeted regression support for ruling 63's first half: "The
// margin comparison in whiff_gate_margin.go compares candidates within the same
// arm only; no cross-arm margin exists in v1."

import (
	"math"
	"testing"
)

// TestWhiffMarginGatesEachArmSeparately is the ruling. One cohort holds a clear
// dense leader with a dense runner-up close behind, and a clear lexical leader
// with no lexical runner-up at all. The dense pair is ambiguous WITHIN its arm and
// both are suppressed; the lexical leader is unaffected by either of them.
func TestWhiffMarginGatesEachArmSeparately(t *testing.T) {
	bar := WhiffAdmissionThreshold()
	cohort := []WhiffCandidate{
		{MemoryID: 1, Score: 0.95, Arm: WhiffArmDense},   // dense leader
		{MemoryID: 2, Score: 0.90, Arm: WhiffArmDense},   // 0.05 behind: ambiguous
		{MemoryID: 3, Score: 4.00, Arm: WhiffArmLexical}, // alone on its arm
	}
	stage := NewWhiffMarginStage(cohort)

	for _, id := range []int64{1, 2} {
		decision := stage.Evaluate(&cohort[id-1])
		if decision.Admit {
			t.Fatalf("dense candidate %d = %+v, want suppressed: 0.95 and 0.90 are %v apart, under the %v bar",
				id, decision, 0.05, bar)
		}
		if decision.Reason != WhiffReasonAmbiguousMargin {
			t.Fatalf("dense candidate %d suppressed as %q, want %q", id, decision.Reason, WhiffReasonAmbiguousMargin)
		}
	}

	lexical := stage.Evaluate(&cohort[2])
	if !lexical.Admit {
		t.Fatalf("lexical leader = %+v, want admitted: the dense arm's ambiguity is not evidence about it (R63)", lexical)
	}
	if lexical.Reason != WhiffReasonAdmittedThreshold {
		t.Fatalf("lexical leader admitted as %q, want %q", lexical.Reason, WhiffReasonAdmittedThreshold)
	}
	if lexical.Applied != bar {
		t.Fatalf("lexical leader Applied = %v, want the live bar %v", lexical.Applied, bar)
	}
}

// TestWhiffMarginStillSuppressesWithinOneArm pins the direction the ruling did NOT
// change: a separated leader on one arm is admitted and its own arm's runner-up is
// not, whatever a different arm holds. Without this, "per arm" could be read as
// "every arm's every candidate."
func TestWhiffMarginStillSuppressesWithinOneArm(t *testing.T) {
	bar := WhiffAdmissionThreshold()
	cohort := []WhiffCandidate{
		{MemoryID: 1, Score: bar + bar + 0.01, Arm: WhiffArmLexical}, // separated leader
		{MemoryID: 2, Score: bar, Arm: WhiffArmLexical},              // its runner-up
		{MemoryID: 3, Score: 0.99, Arm: WhiffArmDense},               // another arm entirely
	}
	stage := NewWhiffMarginStage(cohort)

	if decision := stage.Evaluate(&cohort[0]); !decision.Admit {
		t.Fatalf("separated lexical leader = %+v, want admitted", decision)
	}
	if decision := stage.Evaluate(&cohort[1]); decision.Admit {
		t.Fatalf("lexical runner-up = %+v, want suppressed: this stage gates each arm's leader only", decision)
	}
	if decision := stage.Evaluate(&cohort[2]); !decision.Admit {
		t.Fatalf("dense candidate = %+v, want admitted: it leads its own arm", decision)
	}
}

// TestWhiffMarginAnchorArmIsItsOwnBucket records that the anchor arm is a bucket
// like any other here, even though the live pipeline never routes an anchor to
// this stage (whiff_pipeline_run.go skips it deliberately). Two anchors that DID
// carry scores are compared against each other and not against the dense arm.
func TestWhiffMarginAnchorArmIsItsOwnBucket(t *testing.T) {
	cohort := []WhiffCandidate{
		{MemoryID: 1, Score: 0.99, Arm: WhiffArmAnchor},
		{MemoryID: 2, Score: 0.98, Arm: WhiffArmAnchor},
		{MemoryID: 3, Score: 0.61, Arm: WhiffArmDense},
	}
	stage := NewWhiffMarginStage(cohort)
	if decision := stage.Evaluate(&cohort[0]); decision.Admit {
		t.Fatalf("anchor leader = %+v, want suppressed: its own arm's runner-up is 0.01 behind", decision)
	}
	if decision := stage.Evaluate(&cohort[2]); !decision.Admit {
		t.Fatalf("dense candidate = %+v, want admitted: it is alone on the dense arm", decision)
	}
}

// TestWhiffMarginNonFiniteFailsOnlyItsOwnArm is the fail-closed rule, scoped. A
// NaN score is a defect, and the arm that produced one cannot establish a
// trustworthy margin — but it is not evidence about another arm's separation, so
// it no longer fails the whole cohort closed.
func TestWhiffMarginNonFiniteFailsOnlyItsOwnArm(t *testing.T) {
	cohort := []WhiffCandidate{
		{MemoryID: 1, Score: math.NaN(), Arm: WhiffArmDense},
		{MemoryID: 2, Score: 0.95, Arm: WhiffArmDense},
		{MemoryID: 3, Score: 3.00, Arm: WhiffArmLexical},
	}
	stage := NewWhiffMarginStage(cohort)

	if decision := stage.Evaluate(&cohort[1]); decision.Admit {
		t.Fatalf("dense candidate beside a NaN = %+v, want suppressed: its arm cannot establish a margin", decision)
	} else if decision.Reason != WhiffReasonAmbiguousMargin {
		t.Fatalf("dense candidate suppressed as %q, want %q", decision.Reason, WhiffReasonAmbiguousMargin)
	}
	if decision := stage.Evaluate(&cohort[2]); !decision.Admit {
		t.Fatalf("lexical leader = %+v, want admitted: the NaN was on the dense arm", decision)
	}
	// The NaN candidate itself is refused before any arm lookup, by score.
	if decision := stage.Evaluate(&cohort[0]); decision.Admit || decision.Reason != WhiffReasonBelowThreshold {
		t.Fatalf("the NaN candidate = %+v, want suppressed as %q", decision, WhiffReasonBelowThreshold)
	}
}

// TestWhiffMarginZeroValueAndNilFailClosed keeps the zero value's documented
// behavior across the per-arm rewrite: a stage with no snapshot cannot know what
// is close behind, and a nil candidate is not admitted by anything.
func TestWhiffMarginZeroValueAndNilFailClosed(t *testing.T) {
	zero := WhiffMarginStage{}
	candidate := &WhiffCandidate{MemoryID: 1, Score: 0.99, Arm: WhiffArmDense}
	if decision := zero.Evaluate(candidate); decision.Admit || decision.Reason != WhiffReasonAmbiguousMargin {
		t.Fatalf("zero-value stage = %+v, want suppressed as %q", decision, WhiffReasonAmbiguousMargin)
	}
	if decision := NewWhiffMarginStage(nil).Evaluate(candidate); decision.Admit {
		t.Fatalf("empty cohort admitted a candidate it never saw: %+v", decision)
	}
	if decision := NewWhiffMarginStage([]WhiffCandidate{*candidate}).Evaluate(nil); decision.Admit {
		t.Fatalf("nil candidate = %+v, want suppressed", decision)
	}

	// A candidate whose arm is not in the snapshot is the same unknown: the cohort
	// it was judged against is not the cohort it came from.
	stage := NewWhiffMarginStage([]WhiffCandidate{{MemoryID: 2, Score: 0.99, Arm: WhiffArmDense}})
	stranger := &WhiffCandidate{MemoryID: 3, Score: 0.99, Arm: WhiffArmLexical}
	if decision := stage.Evaluate(stranger); decision.Admit {
		t.Fatalf("candidate from an unsnapshotted arm = %+v, want suppressed", decision)
	}
}
