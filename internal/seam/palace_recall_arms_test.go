package seam

// palace_recall_arms_test.go — W-native; no quarry provenance.
//
// The lookup is the whole surface here, and ruling 57's rule is what it must
// keep: an unrecognized or rejecting reason code names NO arm. A default that
// guessed "dense" would put an unobserved state on the wire for every rejected
// candidate, which is the defect this vocabulary exists to prevent.

import "testing"

func TestPalaceRecallArmOfGateReasonNamesOnlyAcceptedArms(t *testing.T) {
	accepted := map[PalaceRecallGate]string{
		PalaceRecallGatePassedExactAnchor: PalaceRecallArmAnchor,
		PalaceRecallGatePassedDenseFloor:  PalaceRecallArmDense,
		PalaceRecallGatePassedBM25FFloor:  PalaceRecallArmLexical,
	}
	for reason, want := range accepted {
		if got := PalaceRecallArmOfGateReason(reason); got != want {
			t.Errorf("gate reason %q names arm %q, want %q", reason, got, want)
		}
	}
	// Every code that is not an acceptance names no arm, including the three
	// rejections, the empty string and an unregistered value.
	silent := []PalaceRecallGate{
		PalaceRecallGateRejectedEmpty,
		PalaceRecallGateRejectedAllArmsWeak,
		PalaceRecallGateRejectedAmbiguous,
		"",
		"passed_something_new",
	}
	for _, reason := range silent {
		if got := PalaceRecallArmOfGateReason(reason); got != "" {
			t.Errorf("gate reason %q named arm %q; ruling 57 forbids asserting an arm the gate did not publish", reason, got)
		}
	}
}

// The render order of ruling 63 is dense, lexical, anchor. A consumer ordering by
// arm reads it from here, so the order itself is asserted rather than assumed.
func TestPalaceRecallArmsIsRulingSixtyThreesRenderOrder(t *testing.T) {
	arms := PalaceRecallArms()
	want := []string{PalaceRecallArmDense, PalaceRecallArmLexical, PalaceRecallArmAnchor}
	if len(arms) != len(want) {
		t.Fatalf("PalaceRecallArms() = %v, want %v", arms, want)
	}
	for i := range want {
		if arms[i] != want[i] {
			t.Fatalf("PalaceRecallArms() = %v, want %v", arms, want)
		}
	}
	// The returned slice must not alias a package-level array a caller could
	// reorder, because the order IS the contract here.
	arms[0] = "mutated"
	if PalaceRecallArms()[0] != PalaceRecallArmDense {
		t.Fatal("PalaceRecallArms returns a shared slice a caller can reorder")
	}
}
