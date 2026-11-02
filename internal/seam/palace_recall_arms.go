package seam

// palace_recall_arms.go — the ONE declaration of the retrieval arm vocabulary
// and of recall's gate-reason codes, requested by
// docs/claude-code-palace-2e-result-2026-09-22.md "Autonomous work still open":
// "**internal/seam owner**: single declaration of the whiff arm vocabulary and
// gate-reason codes (currently duplicated in
// `internal/tools/palacerecall/evidence.go`)."
//
// W-native; no quarry provenance. The quarry published no per-arm provenance at
// all (quarry internal/agent/tools/palace/palace_memory_recall.go:33-44 carried
// score, rank, database, scope and gate reason and named no arm), so there is
// nothing to lift.
//
// Named split of internal/seam/palace_recall.go, which ruling 34 makes the
// recall leaf's owned wire file, for CLAUDE.md's 300-line bound. It belongs on
// this side of the seam because three packages need the same strings and no two
// of them may import each other:
//
//   - internal/palace declares the typed domain forms over these values
//     (whiff_contract.go's WhiffArm, recall_gate.go's RelevanceReason*) and
//     publishes a gate decision per candidate.
//   - internal/tools/palacerecall reads that published decision back and must
//     name the arm on the wire (ruling 57). A tools family may not import
//     internal/palace — none does — so before this file it had to redeclare the
//     six strings, which evidence.go:46-55 recorded as a request rather than
//     taking the seam edit itself.
//   - internal/toolface renders the arm on the hook block.
//
// Ruling 57 is why the arm has to be nameable at all: "`[?]` is asserting
// 'unknown' when the pipeline knows; that violates 'show state, never assert an
// unobserved state'." Ruling 55 is why the mapping is a LOOKUP and not a second
// test: admission is decided once, by recall's gate, "either arm", and a
// candidate that cleared by the BM25F floor "IS admitted; there is no cosine
// test for it".

// The arm vocabulary of ruling 57. Byte-identical to
// internal/palace/whiff_contract.go's WhiffArm values, which are now the typed
// domain form OF these strings rather than a second spelling of them.
//
// An empty arm is not a fourth value: it means no gate decision was published
// for the candidate (a rejection, or a graph-expanded neighbour that carries no
// decision of its own), which is a genuinely unobserved arm.
const (
	PalaceRecallArmDense   = "dense"
	PalaceRecallArmLexical = "lexical"
	PalaceRecallArmAnchor  = "anchor"
)

// The gate-reason codes recall publishes per candidate and per page
// (PalaceRecallItem.GateReasonCode, PalaceRecallPage.GateReasonCode). The three
// acceptance codes each name the arm that cleared; the three rejection codes
// name no arm, because a rejected candidate cleared no arm's floor.
//
// internal/palace/recall_gate.go's RelevanceReason* constants are the producing
// stage's own names for these same six values; that file is the gate's owner and
// keeps them, and this is the wire vocabulary its consumers read.
const (
	PalaceRecallGatePassedDenseFloor  PalaceRecallGate = "passed_dense_floor"
	PalaceRecallGatePassedBM25FFloor  PalaceRecallGate = "passed_bm25f_floor"
	PalaceRecallGatePassedExactAnchor PalaceRecallGate = "passed_exact_anchor"

	PalaceRecallGateRejectedEmpty       PalaceRecallGate = "rejected_empty"
	PalaceRecallGateRejectedAllArmsWeak PalaceRecallGate = "rejected_all_arms_weak"
	PalaceRecallGateRejectedAmbiguous   PalaceRecallGate = "rejected_ambiguous"
)

// PalaceRecallArmOfGateReason maps a published gate decision to the arm that
// accepted by it. It is a lookup over three values, never a classification: an
// unrecognized, absent or rejecting reason code returns the empty arm, because
// naming an arm for one would be the exact assertion ruling 57 forbids.
//
// The precedence this reflects is the gate's own (anchor, then dense, then
// lexical — internal/palace/recall_gate.go's DecideRelevance, mirrored on the
// whiff path at internal/palace/whiff_arm_evidence.go:89-100), reached by
// reading the decision rather than re-testing a floor.
func PalaceRecallArmOfGateReason(reason PalaceRecallGate) string {
	switch reason {
	case PalaceRecallGatePassedExactAnchor:
		return PalaceRecallArmAnchor
	case PalaceRecallGatePassedDenseFloor:
		return PalaceRecallArmDense
	case PalaceRecallGatePassedBM25FFloor:
		return PalaceRecallArmLexical
	default:
		return ""
	}
}

// PalaceRecallArms returns the three arms in ruling 63's render order (dense,
// lexical, anchor) so a consumer that must order by arm reads the order from
// here instead of writing a fourth copy of the list.
func PalaceRecallArms() []string {
	return []string{PalaceRecallArmDense, PalaceRecallArmLexical, PalaceRecallArmAnchor}
}
