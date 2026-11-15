package palace

// whiff_gate_margin_test.go — Gormlin-native; nothing ported. The earlier
// margin gate had one score scale and therefore no per-arm case to test; its
// cross-arm behavior is the behavior that was replaced. Reference only: the
// earlier margin fixtures live in its
// whiff_anchor_margin_contract_test.go, whose two-candidate ambiguity case
// now tests exact ties under the project lead's approved rule.
//
// This file is the targeted regression support for the rule that the
// margin comparison in whiff_gate_margin.go compares candidates within the same
// arm only; no cross-arm margin exists in v1.

import (
	"errors"
	"math"
	"net/http"
	"testing"
)

type whiffDenyNetwork struct{}

func (whiffDenyNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("network forbidden in whiff fixture")
}

func denyWhiffFixtureNetwork(t *testing.T) {
	t.Helper()
	prior := http.DefaultTransport
	http.DefaultTransport = whiffDenyNetwork{}
	t.Cleanup(func() { http.DefaultTransport = prior })
}

// TestWhiffMarginGatesEachArmSeparately is the rule. One cohort holds a clear
// dense leader with a dense runner-up close behind, and a clear lexical leader
// with no lexical runner-up at all. The unique dense leader and the lexical
// leader both survive, without comparing scores across the two arms.
func TestWhiffMarginGatesEachArmSeparately(t *testing.T) {
	denyWhiffFixtureNetwork(t)
	bar := WhiffAdmissionThreshold()
	cohort := []WhiffCandidate{
		{MemoryID: 1, Score: 0.95, Arm: WhiffArmDense},   // dense leader
		{MemoryID: 2, Score: 0.90, Arm: WhiffArmDense},   // runner-up
		{MemoryID: 3, Score: 4.00, Arm: WhiffArmLexical}, // alone on its arm
	}
	stage := NewWhiffMarginStage(cohort)

	if decision := stage.Evaluate(&cohort[0]); !decision.Admit || decision.Applied != bar {
		t.Fatalf("unique dense leader = %+v, want admitted at floor %v", decision, bar)
	}
	if decision := stage.Evaluate(&cohort[1]); decision.Admit || decision.Reason != WhiffReasonAmbiguousMargin {
		t.Fatalf("dense runner-up = %+v, want suppressed", decision)
	}

	lexical := stage.Evaluate(&cohort[2])
	if !lexical.Admit {
		t.Fatalf("lexical leader = %+v, want admitted: the dense arm's ambiguity is not evidence about it", lexical)
	}
	if lexical.Reason != WhiffReasonAdmittedThreshold {
		t.Fatalf("lexical leader admitted as %q, want %q", lexical.Reason, WhiffReasonAdmittedThreshold)
	}
	if lexical.Applied != bar {
		t.Fatalf("lexical leader Applied = %v, want the live bar %v", lexical.Applied, bar)
	}
}

// TestWhiffMarginStillSuppressesWithinOneArm pins the direction the rule did NOT
// change: a separated leader on one arm is admitted and its own arm's runner-up is
// not, whatever a different arm holds. Without this, "per arm" could be read as
// "every arm's every candidate."
func TestWhiffMarginStillSuppressesWithinOneArm(t *testing.T) {
	denyWhiffFixtureNetwork(t)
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
	denyWhiffFixtureNetwork(t)
	cohort := []WhiffCandidate{
		{MemoryID: 1, Score: 0.99, Arm: WhiffArmAnchor},
		{MemoryID: 2, Score: 0.99, Arm: WhiffArmAnchor},
		{MemoryID: 3, Score: 0.61, Arm: WhiffArmDense},
	}
	stage := NewWhiffMarginStage(cohort)
	if decision := stage.Evaluate(&cohort[0]); decision.Admit {
		t.Fatalf("anchor leader = %+v, want suppressed: its own arm's top scores tie", decision)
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
	denyWhiffFixtureNetwork(t)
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
	denyWhiffFixtureNetwork(t)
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

func TestWhiffMarginDenseLeaderAndTieBoundaries(t *testing.T) {
	denyWhiffFixtureNetwork(t)
	for _, tc := range []struct {
		name               string
		leader, runner     float64
		wantLeaderAdmitted bool
	}{
		{"perfect versus floor", 1, RelevanceDenseFloor, true},
		{"close distinct", 0.95, 0.90, true},
		{"adjacent floats", math.Nextafter(0.9, math.Inf(1)), 0.9, true},
		{"exact tie", 0.9, 0.9, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidates := []WhiffCandidate{{MemoryID: 1, Arm: WhiffArmDense, Score: tc.leader},
				{MemoryID: 2, Arm: WhiffArmDense, Score: tc.runner}}
			stage := NewWhiffMarginStage(candidates)
			leader, runner := stage.Evaluate(&candidates[0]), stage.Evaluate(&candidates[1])
			if leader.Admit != tc.wantLeaderAdmitted || runner.Admit {
				t.Fatalf("leader=%+v runner=%+v; want leader admitted=%v and runner suppressed", leader, runner, tc.wantLeaderAdmitted)
			}
			if !tc.wantLeaderAdmitted && leader.Reason != WhiffReasonAmbiguousMargin {
				t.Fatalf("tied leader reason = %q", leader.Reason)
			}
		})
	}
}
