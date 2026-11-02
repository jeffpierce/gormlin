package palace

// recall_arm_vocabulary_test.go — the regression for the three files
// docs/claude-code-palace-2f-result-2026-09-22.md records as still holding a LOCAL
// COPY of the arm and gate vocabulary: "internal/palace owner (3 one-line edits) —
// `whiff_contract.go:81-83`, `recall_gate.go:34-40`,
// `recall_graph_soft_relevance.go:49-51`: reference `seam.PalaceRecallArm*` /
// `PalaceRecallGate*` instead of local literals."
//
// W-native; no quarry provenance. The quarry published no per-arm provenance and had
// no seam to share.
//
// What is actually protected. The bug a second declaration causes is not a compile
// error — it is three packages agreeing about a string today and one of them being
// edited next round, after which a hook renders `[?]` for an arm the pipeline named,
// a tools family drops a gate reason it does not recognise, and nothing fails. The
// assertions below are therefore equality against seam's constants, which is the ONLY
// thing that can catch a divergence, plus one grep-shaped check that no local literal
// came back.
//
// The grep the brief asks for is run over the source at the top of this file's own
// test run rather than by hand, so the proof travels with the code: a literal
// reintroduced into any of the three files fails
// TestNoArmOrGateLiteralRemainsInTheThreeFiles.

import (
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The typed WhiffArm values ARE seam's strings. A cast comparison is the assertion:
// if either side is edited, the byte values diverge and this fails.
func TestWhiffArmValuesAreTheSeamVocabulary(t *testing.T) {
	for _, row := range []struct {
		arm  WhiffArm
		want string
	}{
		{WhiffArmDense, seam.PalaceRecallArmDense},
		{WhiffArmLexical, seam.PalaceRecallArmLexical},
		{WhiffArmAnchor, seam.PalaceRecallArmAnchor},
	} {
		if string(row.arm) != row.want {
			t.Errorf("WhiffArm %q is not seam's %q", string(row.arm), row.want)
		}
	}
	// And the three are the three: a fourth arm added on one side only would make the
	// hook's render order (ruling 63) incomplete without failing anything else.
	if arms := seam.PalaceRecallArms(); len(arms) != 3 ||
		arms[0] != string(WhiffArmDense) || arms[1] != string(WhiffArmLexical) || arms[2] != string(WhiffArmAnchor) {
		t.Errorf("seam.PalaceRecallArms() = %v, want the three WhiffArm values in ruling 63's render order", arms)
	}
}

// recall_gate.go is the PRODUCER of the six gate reasons; seam is the wire vocabulary
// its consumers read. Both sides must be the same bytes, or a consumer's lookup of a
// published decision silently misses.
func TestRelevanceGateReasonsAreTheSeamVocabulary(t *testing.T) {
	for _, row := range []struct{ got, want string }{
		{RelevanceReasonPassedDenseFloor, string(seam.PalaceRecallGatePassedDenseFloor)},
		{RelevanceReasonPassedBM25FFloor, string(seam.PalaceRecallGatePassedBM25FFloor)},
		{RelevanceReasonPassedExactAnchor, string(seam.PalaceRecallGatePassedExactAnchor)},
		{RelevanceReasonRejectedEmpty, string(seam.PalaceRecallGateRejectedEmpty)},
		{RelevanceReasonRejectedAllArmsWeak, string(seam.PalaceRecallGateRejectedAllArmsWeak)},
		{RelevanceReasonRejectedAmbiguous, string(seam.PalaceRecallGateRejectedAmbiguous)},
	} {
		if row.got != row.want {
			t.Errorf("gate reason %q is not seam's %q", row.got, row.want)
		}
	}
	// The end-to-end consequence, which is what ruling 57 is about: each ACCEPTANCE
	// reason resolves to its arm through seam's lookup, and no rejection names an arm.
	for reason, want := range map[string]string{
		RelevanceReasonPassedDenseFloor:    seam.PalaceRecallArmDense,
		RelevanceReasonPassedBM25FFloor:    seam.PalaceRecallArmLexical,
		RelevanceReasonPassedExactAnchor:   seam.PalaceRecallArmAnchor,
		RelevanceReasonRejectedEmpty:       "",
		RelevanceReasonRejectedAllArmsWeak: "",
		RelevanceReasonRejectedAmbiguous:   "",
	} {
		if got := seam.PalaceRecallArmOfGateReason(seam.PalaceRecallGate(reason)); got != want {
			t.Errorf("the arm of gate reason %q = %q, want %q", reason, got, want)
		}
	}
}

// The soft-relevance gate publishes the same three ACCEPTANCE decisions over the same
// arms. Its rejection and threshold rules are its own vocabulary and are deliberately
// NOT seam's, which this also pins: promoting them would invent three wire values no
// consumer reads.
func TestSoftRelevanceAcceptanceRulesAreTheSeamVocabulary(t *testing.T) {
	for _, row := range []struct{ got, want string }{
		{string(SoftRelRuleExactAnchor), string(seam.PalaceRecallGatePassedExactAnchor)},
		{SoftRelRuleDenseFloor, string(seam.PalaceRecallGatePassedDenseFloor)},
		{string(SoftRelRuleBM25FFloor), string(seam.PalaceRecallGatePassedBM25FFloor)},
	} {
		if row.got != row.want {
			t.Errorf("soft-relevance rule %q is not seam's %q", row.got, row.want)
		}
	}
	for _, own := range []string{SoftRelRuleNoQueryEvidence, SoftRelRuleBelowQueryFloor, SoftRelRuleDelegateHard} {
		if seam.PalaceRecallArmOfGateReason(seam.PalaceRecallGate(own)) != "" {
			t.Errorf("this gate's own rule %q resolves to an arm; only the three acceptance rules may", own)
		}
	}
}

// The grep the brief asks for, as a check rather than a claim: none of the three files
// spells an arm or gate string as its own literal any more. Each file is allowed to
// MENTION the words in prose, so only quoted literals are examined.
func TestNoArmOrGateLiteralRemainsInTheThreeFiles(t *testing.T) {
	literals := []string{
		`"dense"`, `"lexical"`, `"anchor"`,
		`"passed_dense_floor"`, `"passed_bm25f_floor"`, `"passed_exact_anchor"`,
		`"rejected_empty"`, `"rejected_all_arms_weak"`, `"rejected_ambiguous"`,
	}
	for _, name := range []string{"whiff_contract.go", "recall_gate.go", "recall_graph_soft_relevance.go"} {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			code := line
			if comment := strings.Index(code, "//"); comment >= 0 {
				code = code[:comment]
			}
			for _, literal := range literals {
				if strings.Contains(code, literal) {
					t.Errorf("%s still declares the literal %s: %s", name, literal, strings.TrimSpace(line))
				}
			}
		}
	}
}
