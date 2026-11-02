package palace

// Provenance: ported from gormlin-app internal/palace/relevance_gate.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-recall.v1.md, stage 6 (relevance gate): "Its two
// floors are contract constants in v1 — dense 0.60 and BM25F 1.0 — not
// configuration and not a leaf's knob (ruling 11) ... Per candidate, in
// order: an exact-anchor hit accepts as passed_exact_anchor; otherwise a
// present dense cosine at or above 0.60 accepts as passed_dense_floor;
// otherwise a present BM25F score at or above 1.0 accepts as
// passed_bm25f_floor; otherwise the candidate is rejected_all_arms_weak. NaN
// and infinity never clear a floor. Then the ambiguity rule ..."
//
// Adaptation at the type seam: none beyond candidate identity — the gate
// reads only FusedCandidate.Trace's raw per-arm evidence, which already
// carries no Memory reference after recall_fusion.go's adaptation, so
// relevanceCandidateID drops its Memory-pointer fallback and returns
// candidate.ID directly.

import (
	"math"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// RelevanceDenseFloor is a contract constant in v1 (ruling 11): moving it
	// is a later amendment through the configuration authority, never an
	// edit inside this stage.
	RelevanceDenseFloor = 0.60
	// RelevanceBM25FFloor is a contract constant in v1 (ruling 11).
	RelevanceBM25FFloor = 1.0
)

// Relevance gate reason codes are stable machine-readable explanations for
// both accepted and rejected candidates.
//
// The six values ARE internal/seam/palace_recall_arms.go's PalaceRecallGate*
// strings, referenced rather than respelled. This stage is their PRODUCER — that
// file's own header says so ("internal/palace/recall_gate.go's RelevanceReason*
// constants are the producing stage's own names for these same six values; that
// file is the gate's owner") — and the seam side exists because three packages
// that may not import each other read the same published decision. Referencing
// keeps the producer's names while leaving one declaration of the bytes, which is
// what docs/claude-code-palace-2f-result-2026-09-22.md records as open here.
const (
	RelevanceReasonPassedDenseFloor  = string(seam.PalaceRecallGatePassedDenseFloor)
	RelevanceReasonPassedBM25FFloor  = string(seam.PalaceRecallGatePassedBM25FFloor)
	RelevanceReasonPassedExactAnchor = string(seam.PalaceRecallGatePassedExactAnchor)

	RelevanceReasonRejectedEmpty       = string(seam.PalaceRecallGateRejectedEmpty)
	RelevanceReasonRejectedAllArmsWeak = string(seam.PalaceRecallGateRejectedAllArmsWeak)
	RelevanceReasonRejectedAmbiguous   = string(seam.PalaceRecallGateRejectedAmbiguous)
)

// RelevanceGateDecision records the decision for one fused candidate. ID is
// copied from the candidate so callers can log the decision without retaining
// a second pointer to the candidate.
type RelevanceGateDecision struct {
	ID         int64
	Accepted   bool
	ReasonCode string
}

// RelevanceGateResult is the first-class result of applying the relevance
// gate. An empty Candidates slice with a rejection reason is a successful,
// non-error no-answer outcome.
type RelevanceGateResult struct {
	Candidates []FusedCandidate
	Decisions  []RelevanceGateDecision
	ReasonCode string
}

// DecideRelevance evaluates one candidate using only the raw evidence carried
// by FusionTrace. FusionScore is deliberately not consulted: it is rank
// arithmetic and has no calibrated relevance meaning.
func DecideRelevance(candidate FusedCandidate) RelevanceGateDecision {
	decision := RelevanceGateDecision{
		ID:         relevanceCandidateID(candidate),
		ReasonCode: string(RelevanceReasonRejectedAllArmsWeak),
	}

	trace := candidate.Trace
	if trace == nil {
		return decision
	}

	if trace.Anchor != nil || trace.AnchorRank > 0 || trace.AnchorKind != "" {
		decision.Accepted = true
		decision.ReasonCode = string(RelevanceReasonPassedExactAnchor)
		return decision
	}

	if dense, present := relevanceDenseRawCosine(trace); present &&
		relevanceAtLeast(dense, RelevanceDenseFloor) {
		decision.Accepted = true
		decision.ReasonCode = string(RelevanceReasonPassedDenseFloor)
		return decision
	}

	if lexical, present := relevanceBM25FScore(trace); present &&
		relevanceAtLeast(lexical, RelevanceBM25FFloor) {
		decision.Accepted = true
		decision.ReasonCode = string(RelevanceReasonPassedBM25FFloor)
		return decision
	}

	return decision
}

// GateFusedCandidates filters a fused list using carried raw evidence. The
// input order is preserved among accepted candidates, and the input is not
// modified. If dense and lexical floors identify disjoint candidates, the
// evidence is ambiguous and the gate returns an honest empty set.
func GateFusedCandidates(candidates []FusedCandidate) RelevanceGateResult {
	if len(candidates) == 0 {
		return RelevanceGateResult{ReasonCode: string(RelevanceReasonRejectedEmpty)}
	}

	decisions := make([]RelevanceGateDecision, len(candidates))
	denseIDs := make(map[int64]struct{})
	lexicalIDs := make(map[int64]struct{})
	hasExactAnchor := false
	for i, candidate := range candidates {
		decisions[i] = DecideRelevance(candidate)
		if decisions[i].ReasonCode == RelevanceReasonPassedExactAnchor {
			hasExactAnchor = true
		}
		trace := candidate.Trace
		if trace == nil {
			continue
		}
		id := decisions[i].ID
		if dense, present := relevanceDenseRawCosine(trace); present &&
			relevanceAtLeast(dense, RelevanceDenseFloor) {
			denseIDs[id] = struct{}{}
		}
		if lexical, present := relevanceBM25FScore(trace); present &&
			relevanceAtLeast(lexical, RelevanceBM25FFloor) {
			lexicalIDs[id] = struct{}{}
		}
	}

	if !hasExactAnchor && len(denseIDs) > 0 && len(lexicalIDs) > 0 &&
		!relevanceIDSetsOverlap(denseIDs, lexicalIDs) {
		for i := range decisions {
			if decisions[i].Accepted {
				decisions[i].Accepted = false
				decisions[i].ReasonCode = string(RelevanceReasonRejectedAmbiguous)
			}
		}
		return RelevanceGateResult{
			Decisions:  decisions,
			ReasonCode: string(RelevanceReasonRejectedAmbiguous),
		}
	}

	accepted := make([]FusedCandidate, 0, len(candidates))
	reason := RelevanceReasonRejectedAllArmsWeak
	for i, decision := range decisions {
		if !decision.Accepted {
			continue
		}
		accepted = append(accepted, candidates[i])
		if reason == RelevanceReasonRejectedAllArmsWeak ||
			decision.ReasonCode == RelevanceReasonPassedExactAnchor {
			reason = string(seam.PalaceRecallGate(decision.ReasonCode))
		}
	}
	if len(accepted) == 0 {
		accepted = nil
	}
	return RelevanceGateResult{
		Candidates: accepted,
		Decisions:  decisions,
		ReasonCode: string(reason),
	}
}

func relevanceCandidateID(candidate FusedCandidate) int64 {
	return candidate.ID
}

func relevanceDenseRawCosine(trace *FusionTrace) (float64, bool) {
	if trace == nil {
		return 0, false
	}
	present := trace.Dense != nil || trace.DenseRank > 0 || trace.DenseRawCosine != 0
	if !present {
		return 0, false
	}
	score := trace.DenseRawCosine
	if score == 0 && trace.Dense != nil {
		score = trace.Dense.RawCosine
	}
	return score, true
}

func relevanceBM25FScore(trace *FusionTrace) (float64, bool) {
	if trace == nil {
		return 0, false
	}
	present := trace.BM25F != nil || trace.BM25FRank > 0 || trace.BM25FScore != 0
	if !present {
		return 0, false
	}
	score := trace.BM25FScore
	if score == 0 && trace.BM25F != nil {
		score = trace.BM25F.Score
	}
	return score, true
}

func relevanceAtLeast(value, floor float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= floor
}

func relevanceIDSetsOverlap(left, right map[int64]struct{}) bool {
	if len(left) > len(right) {
		left, right = right, left
	}
	for id := range left {
		if _, ok := right[id]; ok {
			return true
		}
	}
	return false
}
