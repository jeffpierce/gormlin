package palace

// Provenance: ported from gormlin-app internal/palace/fusion_rrf_test.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21). Same header
// as recall_fusion.go. Adaptation: candidates are built from IDs instead of
// *Memory, and DenseVectorSpace{Dims} assertions become VectorCohort
// assertions.

import (
	"math"
	"reflect"
	"testing"
)

func TestFusionRRFRanksOnlyAndCarriesTrace(t *testing.T) {
	cohort := VectorCohort{Model: "m", Dimensions: 3}
	got := FuseRRF(FusionArms{
		Lexical: []BM25FCandidate{
			{
				ID:    1,
				Score: 999,
				Rank:  1,
				Evidence: BM25FEvidence{
					MatchedFields: []string{FieldSubject, FieldTags},
				},
			},
		},
		Anchor: []AnchorCandidate{{ID: 3, Rank: 1, Kind: AnchorKindTicket}},
		Dense: DenseCandidateReport{Candidates: []DenseCandidate{
			{ID: 2, RawCosine: -1, Cohort: cohort},
			{ID: 1, RawCosine: 1, Cohort: cohort},
		}},
	}, 0)

	if ids := rrfTestIDs(got); !reflect.DeepEqual(ids, []int64{1, 2, 3}) {
		t.Fatalf("rank-only order = %v, want [1 2 3]", ids)
	}
	if got[0].FusionScore != 1.5 {
		t.Fatalf("ID 1 fusion score = %v, want 1.5", got[0].FusionScore)
	}
	if got[0].Trace == nil || got[0].Trace.BM25F == nil || got[0].Trace.Dense == nil {
		t.Fatal("ID 1 trace did not retain both arm candidates")
	}
	if got[0].Trace.BM25F.Score != 999 || got[0].Trace.BM25FRank != 1 {
		t.Fatalf("lexical trace = %+v, want raw score 999 and rank 1", got[0].Trace)
	}
	if !reflect.DeepEqual(got[0].Trace.BM25FMatchedFields, []string{FieldSubject, FieldTags}) {
		t.Fatalf("matched-field trace = %v", got[0].Trace.BM25FMatchedFields)
	}
	if got[0].Trace.Dense.RawCosine != 1 || got[0].Trace.DenseRank != 2 || got[0].Trace.DenseCohort != cohort {
		t.Fatalf("dense trace = %+v", got[0].Trace)
	}
	anchorResult := rrfTestCandidateForID(got, 3)
	if anchorResult == nil || anchorResult.Trace == nil || anchorResult.Trace.Anchor == nil || anchorResult.Trace.Anchor.Kind != AnchorKindTicket {
		t.Fatalf("anchor trace = %+v", anchorResult)
	}
}

func TestFusionRRFDoesNotRescaleExistingArm(t *testing.T) {
	one := FuseRRF(FusionArms{Dense: DenseCandidateReport{Candidates: []DenseCandidate{
		{ID: 1, RawCosine: 0.2},
	}}}, 60)
	two := FuseRRF(FusionArms{Dense: DenseCandidateReport{Candidates: []DenseCandidate{
		{ID: 1, RawCosine: 0.2},
		{ID: 2, RawCosine: 0.9},
	}}}, 60)
	if len(one) != 1 || len(two) != 2 {
		t.Fatalf("candidate counts = %d, %d; want 1, 2", len(one), len(two))
	}
	if math.Abs(one[0].FusionScore-two[0].FusionScore) > 1e-15 {
		t.Fatalf("existing contribution changed from %v to %v", one[0].FusionScore, two[0].FusionScore)
	}
}

func TestFusionRRFTieBreakIsDeterministic(t *testing.T) {
	for run := 0; run < 10; run++ {
		got := FuseRRF(FusionArms{
			Anchor: []AnchorCandidate{
				{ID: 9, Rank: 1},
				{ID: 2, Rank: 1},
				{ID: 5, Rank: 1},
			},
		}, 60)
		if ids := rrfTestIDs(got); !reflect.DeepEqual(ids, []int64{2, 5, 9}) {
			t.Fatalf("run %d tie order = %v, want [2 5 9]", run, ids)
		}
	}
}

func TestRankAnchorIDs(t *testing.T) {
	got := RankAnchorIDs([]int64{9, 2}, AnchorKindSymbol)
	want := []AnchorCandidate{
		{ID: 9, Rank: 1, Kind: AnchorKindSymbol},
		{ID: 2, Rank: 2, Kind: AnchorKindSymbol},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ranked anchor IDs = %+v, want %+v", got, want)
	}
}

func rrfTestIDs(candidates []FusedCandidate) []int64 {
	ids := make([]int64, len(candidates))
	for i, candidate := range candidates {
		ids[i] = candidate.ID
	}
	return ids
}

func rrfTestCandidateForID(candidates []FusedCandidate, id int64) *FusedCandidate {
	for i := range candidates {
		if candidates[i].ID == id {
			return &candidates[i]
		}
	}
	return nil
}
