package palace

// Provenance: ported from gormlin-app internal/palace/similarity_margin_test.go
// at commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-port-manifest.v1.md §6. Ref type only:
// SimilarityRecord.Target is now a bare int64
// (similarity_types.go).

import (
	"math"
	"reflect"
	"testing"
)

func TestComputeSimilarityMarginsHandComputed(t *testing.T) {
	records := []SimilarityRecord{
		{Target: 2, Score: 0.92, Rank: 1},
		{Target: 3, Score: 0.74, Rank: 2},
		{Target: 4, Score: 0.61, Rank: 3},
	}
	original := append([]SimilarityRecord(nil), records...)

	got := ComputeSimilarityMargins(records, SimilarityPolicy{Threshold: 0.50})
	wantMargins := []float64{0.18, 0.13, 0.11}
	if len(got) != len(wantMargins) {
		t.Fatalf("record count = %d, want %d", len(got), len(wantMargins))
	}
	for i, want := range wantMargins {
		if math.Abs(got[i].Margin-want) > 1e-12 {
			t.Errorf("record %d margin = %.12f, want hand-computed %.2f", i+1, got[i].Margin, want)
		}
	}
	if !reflect.DeepEqual(records, original) {
		t.Fatalf("margin computation modified input: got %#v, want %#v", records, original)
	}
	got[0].Margin = 99
	if records[0].Margin != 0 {
		t.Fatal("margin computation returned an aliased record slice")
	}
}

func TestSimilarityMarginFiltering(t *testing.T) {
	records := []SimilarityRecord{
		{Target: 2, Score: 0.92, Rank: 1},
		{Target: 3, Score: 0.74, Rank: 2},
		{Target: 4, Score: 0.61, Rank: 3},
	}

	tests := []struct {
		name   string
		policy SimilarityPolicy
		want   []int64
	}{
		{
			name:   "floor admits only the clearly separated record",
			policy: SimilarityPolicy{Threshold: 0.50, Margin: 0.14},
			want:   []int64{2},
		},
		{
			name:   "floor equal to margin admits the record",
			policy: SimilarityPolicy{Threshold: 0.50, Margin: 0.13},
			want:   []int64{2, 3},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ApplySimilarityMarginPolicy(records, tt.policy)
			gotIDs := make([]int64, 0, len(got))
			for _, record := range got {
				gotIDs = append(gotIDs, record.Target)
			}
			if !reflect.DeepEqual(gotIDs, tt.want) {
				t.Fatalf("admitted IDs = %v, want %v", gotIDs, tt.want)
			}
		})
	}
}

func TestSimilarityMarginsTieHandling(t *testing.T) {
	records := []SimilarityRecord{
		{Target: 2, Score: 0.80},
		{Target: 3, Score: 0.80},
		{Target: 4, Score: 0.60},
	}

	got := ComputeSimilarityMargins(records, SimilarityPolicy{Threshold: 0.50})
	if got[0].Margin != 0 {
		t.Errorf("equal adjacent scores margin = %v, want 0", got[0].Margin)
	}
	if math.Abs(got[1].Margin-0.20) > 1e-12 {
		t.Errorf("second tied record margin = %.12f, want 0.20", got[1].Margin)
	}

	admitted := ApplySimilarityMarginPolicy(records, SimilarityPolicy{Threshold: 0.50, Margin: 0.01})
	if len(admitted) != 2 || admitted[0].Target != 3 || admitted[1].Target != 4 {
		t.Fatalf("positive-floor tie admission = %v, want records [3 4]", admitted)
	}
}

func TestSimilarityMarginsSingleCandidateUsesThreshold(t *testing.T) {
	records := []SimilarityRecord{{Target: 9, Score: 0.73}}

	got := ComputeSimilarityMargins(records, SimilarityPolicy{Threshold: 0.60})
	if len(got) != 1 {
		t.Fatalf("record count = %d, want 1", len(got))
	}
	if math.Abs(got[0].Margin-0.13) > 1e-12 {
		t.Errorf("single-candidate margin = %.12f, want score 0.73 - threshold 0.60 = 0.13", got[0].Margin)
	}
}

func TestSimilarityMarginZeroPolicyIsNoOp(t *testing.T) {
	records := []SimilarityRecord{
		{Target: 2, Score: 0.92},
		{Target: 3, Score: 0.74},
		{Target: 4, Score: 0.61},
	}

	got := ApplySimilarityMarginPolicy(records, SimilarityPolicy{})
	if len(got) != len(records) {
		t.Fatalf("zero-policy admitted count = %d, want all %d candidates", len(got), len(records))
	}
	for i := range records {
		if got[i].Target != records[i].Target || got[i].Score != records[i].Score {
			t.Errorf("zero-policy record %d = %#v, want unchanged candidate %#v", i+1, got[i], records[i])
		}
	}
	wantMargins := []float64{0.18, 0.13, 0.61}
	for i, want := range wantMargins {
		if math.Abs(got[i].Margin-want) > 1e-12 {
			t.Errorf("zero-policy record %d margin = %.12f, want %.2f", i+1, got[i].Margin, want)
		}
	}
}

func TestSimilarityMarginAdmissionPredicate(t *testing.T) {
	tests := []struct {
		name   string
		margin float64
		floor  float64
		want   bool
	}{
		{name: "zero floor admits zero margin", margin: 0, floor: 0, want: true},
		{name: "zero floor admits negative margin", margin: -0.10, floor: 0, want: true},
		{name: "positive floor admits equal margin", margin: 0.20, floor: 0.20, want: true},
		{name: "positive floor rejects smaller margin", margin: 0.19, floor: 0.20, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SimilarityMarginAdmitted(tt.margin, SimilarityPolicy{Margin: tt.floor})
			if got != tt.want {
				t.Errorf("SimilarityMarginAdmitted(%v, floor %v) = %v, want %v", tt.margin, tt.floor, got, tt.want)
			}
		})
	}
}
