package palace

// Provenance: ported from gormlin-app internal/palace/similarity_stats_test.go
// at commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-port-manifest.v1.md §6. Adapted from
// *SimilarityIndex.Stats to the pure similarityComputeStats
// function over a map[int64][]SimilarityRecord (similarity_stats.go).
// StaleVectors/UnknownModel/Phantom drop from the fixture and the assertions:
// they are not part of SimilarityStats in this leaf (similarity_types.go) —
// subsumed by the projection seam's VectorCohort/View.VectorCohorts and by
// the wire shape's cohort-coverage fields, and Phantom is structurally zero
// under a whole-view rebuild (palace-similarity.v1.md, "State ownership").

import "testing"

func TestSimilarityComputeStatsExactCounts(t *testing.T) {
	neighbors := map[int64][]SimilarityRecord{
		10: {
			{Target: 11, Reciprocal: true},
			{Target: 12, Reciprocal: false},
			{Target: 13, Reciprocal: true},
		},
		20: {
			{Target: 21, Reciprocal: true},
			{Target: 22, Reciprocal: false},
		},
	}

	// Hand-counted fixture: 2 sources, 5 records, 3 reciprocal records.
	got := similarityComputeStats(neighbors)
	want := SimilarityStats{Sources: 2, Records: 5, Reciprocal: 3}
	if got != want {
		t.Fatalf("similarityComputeStats() = %#v, want %#v", got, want)
	}
	t.Logf("positive control: non-empty fixture produced %#v", got)
}

func TestSimilarityComputeStatsEmpty(t *testing.T) {
	if got := similarityComputeStats(nil); got != (SimilarityStats{}) {
		t.Fatalf("similarityComputeStats(nil) = %#v, want all zero", got)
	}
	if got := similarityComputeStats(map[int64][]SimilarityRecord{}); got != (SimilarityStats{}) {
		t.Fatalf("similarityComputeStats(empty map) = %#v, want all zero", got)
	}
}

func TestSimilarityComputeStatsReciprocalCounting(t *testing.T) {
	tests := []struct {
		name        string
		reciprocal  []bool
		wantRecords int
		wantRecip   int
	}{
		{name: "none", reciprocal: []bool{false, false}, wantRecords: 2, wantRecip: 0},
		{name: "one", reciprocal: []bool{true, false, false}, wantRecords: 3, wantRecip: 1},
		{name: "all", reciprocal: []bool{true, true, true}, wantRecords: 3, wantRecip: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			records := make([]SimilarityRecord, len(tt.reciprocal))
			for i, reciprocal := range tt.reciprocal {
				records[i] = SimilarityRecord{Reciprocal: reciprocal}
			}
			got := similarityComputeStats(map[int64][]SimilarityRecord{50: records})
			if got.Records != tt.wantRecords {
				t.Fatalf("similarityComputeStats().Records = %d, want %d", got.Records, tt.wantRecords)
			}
			if got.Reciprocal != tt.wantRecip {
				t.Fatalf("similarityComputeStats().Reciprocal = %d, want %d", got.Reciprocal, tt.wantRecip)
			}
		})
	}
}
