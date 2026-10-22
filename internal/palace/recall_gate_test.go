package palace

// Provenance: ported from gormlin-app internal/palace/relevance_gate_test.go
// at commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21). Same
// header as recall_gate.go. Adaptation: fusedRelevanceCandidate builds
// FusedCandidate by ID instead of Memory pointer; assertions are unchanged.

import (
	"math"
	"testing"
)

func TestRelevanceGateIgnoresFusionScore(t *testing.T) {
	weak := fusedRelevanceCandidate(1, 0.10, 0, 1e9)
	strong := fusedRelevanceCandidate(2, 0.90, 0, 0)

	got := GateFusedCandidates([]FusedCandidate{weak, strong})
	if got.ReasonCode != RelevanceReasonPassedDenseFloor {
		t.Fatalf("reason = %q, want %q", got.ReasonCode, RelevanceReasonPassedDenseFloor)
	}
	if len(got.Candidates) != 1 || got.Candidates[0].ID != 2 {
		t.Fatalf("accepted candidates = %+v, want only dense candidate 2", got.Candidates)
	}
	if got.Decisions[0].ReasonCode == "" || got.Decisions[1].ReasonCode == "" {
		t.Fatal("every candidate decision must carry a reason code")
	}
}

func TestRelevanceGateExactAnchorPassesWithoutScores(t *testing.T) {
	candidate := FusedCandidate{
		ID: 7,
		Trace: &FusionTrace{
			Anchor:         &AnchorCandidate{ID: 7, Rank: 1, Kind: AnchorKindTicket},
			Dense:          &DenseCandidate{RawCosine: -1},
			DenseRawCosine: -1,
		},
	}

	got := GateFusedCandidates([]FusedCandidate{candidate})
	if !got.Decisions[0].Accepted {
		t.Fatal("exact-anchor candidate was rejected")
	}
	if got.ReasonCode != RelevanceReasonPassedExactAnchor {
		t.Fatalf("reason = %q, want %q", got.ReasonCode, RelevanceReasonPassedExactAnchor)
	}
}

func TestRelevanceGateUsesRawBM25FScore(t *testing.T) {
	candidate := FusedCandidate{
		ID: 11,
		Trace: &FusionTrace{
			BM25F:      &BM25FCandidate{Score: RelevanceBM25FFloor},
			BM25FScore: RelevanceBM25FFloor,
			BM25FRank:  1,
		},
	}

	got := GateFusedCandidates([]FusedCandidate{candidate})
	if len(got.Candidates) != 1 || got.ReasonCode != RelevanceReasonPassedBM25FFloor {
		t.Fatalf("result = %+v, want BM25F floor pass", got)
	}
}

func TestRelevanceGateRejectsWeakAndEmptyInputs(t *testing.T) {
	weak := GateFusedCandidates([]FusedCandidate{fusedRelevanceCandidate(3, 0.01, 0, 0)})
	if len(weak.Candidates) != 0 || weak.ReasonCode != RelevanceReasonRejectedAllArmsWeak {
		t.Fatalf("weak result = %+v, want empty all-arms-weak result", weak)
	}

	empty := GateFusedCandidates(nil)
	if len(empty.Candidates) != 0 || empty.ReasonCode != RelevanceReasonRejectedEmpty {
		t.Fatalf("empty result = %+v, want empty rejection", empty)
	}
}

func TestRelevanceGateRejectsDisjointStrongArmsAsAmbiguous(t *testing.T) {
	dense := fusedRelevanceCandidate(21, 0.90, 0, 0)
	lexical := fusedRelevanceCandidate(22, 0, RelevanceBM25FFloor, 0)

	got := GateFusedCandidates([]FusedCandidate{dense, lexical})
	if len(got.Candidates) != 0 || got.ReasonCode != RelevanceReasonRejectedAmbiguous {
		t.Fatalf("ambiguous result = %+v, want empty ambiguous result", got)
	}
}

func TestRelevanceGateNeverClearsFloorOnNaNOrInf(t *testing.T) {
	nan := fusedRelevanceCandidate(31, 0, 0, 0)
	nan.Trace.Dense = &DenseCandidate{RawCosine: math.NaN()}
	nan.Trace.DenseRawCosine = math.NaN()
	nan.Trace.DenseRank = 1

	got := GateFusedCandidates([]FusedCandidate{nan})
	if got.Decisions[0].Accepted || got.ReasonCode != RelevanceReasonRejectedAllArmsWeak {
		t.Fatalf("NaN dense result = %+v, want rejected_all_arms_weak", got)
	}
}

func fusedRelevanceCandidate(id int64, dense, bm25f, fusionScore float64) FusedCandidate {
	trace := &FusionTrace{}
	if dense != 0 {
		trace.Dense = &DenseCandidate{RawCosine: dense}
		trace.DenseRawCosine = dense
		trace.DenseRank = 1
	}
	if bm25f != 0 {
		trace.BM25F = &BM25FCandidate{Score: bm25f}
		trace.BM25FScore = bm25f
		trace.BM25FRank = 1
	}
	return FusedCandidate{ID: id, FusionScore: fusionScore, Trace: trace}
}
