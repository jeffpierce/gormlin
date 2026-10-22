package palace

// Provenance: ported from gormlin-app internal/palace/similarity_scan_test.go
// at commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-port-manifest.v1.md §6. Ref type only: the
// quarry fixtures keyed vectors by MemoryRef{DB, ID}
// to also exercise cross-database tie order (DB then ID ascending); this
// leaf's ScanVectors is single-View, keyed by a bare int64
// (palace-similarity.v1.md, "Identity": "a v1 neighborhood never crosses
// databases"), so each two-part quarry ref is mapped to one distinct int64 ID
// that preserves the original ascending tie order: alpha:1=1, alpha:2=2,
// beta:1=3, beta:2=4. Assertions, scores and structure are otherwise
// unchanged.

import (
	"math"
	"math/rand"
	"reflect"
	"testing"
)

func TestScanVectorsHandComputed(t *testing.T) {
	vectors := map[int64][]float32{
		4: {3, 0, 4}, // was beta:2
		2: {3, 4, 0}, // was alpha:2
		3: {0, 4, 3}, // was beta:1
		1: {1, 0, 0}, // was alpha:1
	}

	// Hand-computed fixture: |[1,0,0]|=1 and |[3,4,0]|=5, so their
	// cosine is 3/5 = 0.60. The [3,4,0] and [0,4,3] dot product is
	// 16 and both norms are 5, so their cosine is 16/25 = 0.64.
	// The remaining admitted pair is [1,0,0]·[3,0,4]/(1*5)=0.60;
	// all other pair scores are below the 0.60 threshold.
	got := ScanVectors(vectors, SimilarityPolicy{
		Threshold: 0.60,
		TopK:      2,
	})

	want := []struct {
		source  int64
		targets []int64
		scores  []float64
	}{
		{source: 1, targets: []int64{2, 4}, scores: []float64{0.60, 0.60}},
		{source: 2, targets: []int64{3, 1}, scores: []float64{0.64, 0.60}},
		{source: 3, targets: []int64{2}, scores: []float64{0.64}},
		{source: 4, targets: []int64{1}, scores: []float64{0.60}},
	}

	if len(got) != len(want) {
		t.Fatalf("neighborhood count = %d, want %d: %#v", len(got), len(want), got)
	}
	for i, expected := range want {
		neighborhood := got[i]
		if neighborhood.Source != expected.source {
			t.Errorf("neighborhood[%d].Source = %+v, want %+v", i, neighborhood.Source, expected.source)
		}
		if len(neighborhood.Records) != len(expected.targets) {
			t.Fatalf("neighborhood[%d] record count = %d, want %d: %#v", i, len(neighborhood.Records), len(expected.targets), neighborhood.Records)
		}
		for j, record := range neighborhood.Records {
			if record.Target != expected.targets[j] {
				t.Errorf("neighborhood[%d].Records[%d].Target = %+v, want %+v", i, j, record.Target, expected.targets[j])
			}
			if math.Abs(record.Score-expected.scores[j]) > 1e-6 {
				t.Errorf("neighborhood[%d].Records[%d].Score = %.9f, want %.2f", i, j, record.Score, expected.scores[j])
			}
			if record.Rank != j+1 {
				t.Errorf("neighborhood[%d].Records[%d].Rank = %d, want %d", i, j, record.Rank, j+1)
			}
			if record.Margin != 0 || record.Reciprocal {
				t.Errorf("neighborhood[%d].Records[%d] policy fields = %+v, want zero-valued", i, j, record)
			}
		}
	}
}

func TestScanVectorsDeterministicForRebuiltMaps(t *testing.T) {
	entries := []struct {
		id  int64
		vec []float32
	}{
		{id: 1, vec: []float32{3, 0, 4}},
		{id: 2, vec: []float32{3, 4, 0}},
		{id: 3, vec: []float32{0, 4, 3}},
		{id: 4, vec: []float32{1, 0, 0}},
	}
	policy := SimilarityPolicy{Threshold: 0.60, TopK: 3}

	build := func(order []int) map[int64][]float32 {
		vectors := make(map[int64][]float32, len(order))
		for _, index := range order {
			vectors[entries[index].id] = append([]float32(nil), entries[index].vec...)
		}
		return vectors
	}

	baseOrder := []int{0, 1, 2, 3}
	want := ScanVectors(build(baseOrder), policy)
	rng := rand.New(rand.NewSource(20260827))
	for iteration := 0; iteration < 32; iteration++ {
		order := append([]int(nil), baseOrder...)
		rng.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
		got := ScanVectors(build(order), policy)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("iteration %d produced different output:\n got: %#v\nwant: %#v", iteration, got, want)
		}
	}
}

func TestScanVectorsThresholdBoundary(t *testing.T) {
	var source, target int64 = 1, 2
	got := ScanVectors(map[int64][]float32{
		source: {1, 0},
		target: {3, 4},
	}, SimilarityPolicy{Threshold: 0.60, TopK: 1})

	neighborhood := scanTestNeighborhood(t, got, source)
	if len(neighborhood.Records) != 1 {
		t.Fatalf("boundary record count = %d, want 1: %#v", len(neighborhood.Records), neighborhood.Records)
	}
	if neighborhood.Records[0].Target != target {
		t.Errorf("boundary target = %+v, want %+v", neighborhood.Records[0].Target, target)
	}
	if math.Abs(neighborhood.Records[0].Score-0.60) > 1e-6 {
		t.Errorf("boundary score = %.9f, want 0.60", neighborhood.Records[0].Score)
	}
}

func TestScanVectorsTopKCap(t *testing.T) {
	var source, second, third, fourth int64 = 1, 2, 3, 4
	got := ScanVectors(map[int64][]float32{
		third:  {4, 3}, // cosine 0.80 with source
		source: {1, 0},
		fourth: {1, 0}, // cosine 1.00 with source
		second: {3, 4}, // cosine 0.60 with source
	}, SimilarityPolicy{Threshold: 0.50, TopK: 2})

	neighborhood := scanTestNeighborhood(t, got, source)
	if len(neighborhood.Records) != 2 {
		t.Fatalf("TopK record count = %d, want 2: %#v", len(neighborhood.Records), neighborhood.Records)
	}
	want := []struct {
		target int64
		score  float64
		rank   int
	}{{fourth, 1.00, 1}, {third, 0.80, 2}}
	for i, expected := range want {
		record := neighborhood.Records[i]
		if record.Target != expected.target || record.Rank != expected.rank {
			t.Errorf("record[%d] = %+v, want target=%+v rank=%d", i, record, expected.target, expected.rank)
		}
		if math.Abs(record.Score-expected.score) > 1e-6 {
			t.Errorf("record[%d].Score = %.9f, want %.2f", i, record.Score, expected.score)
		}
	}
}

func TestScanVectorsExcludesSelfPairs(t *testing.T) {
	var source, target int64 = 1, 2
	got := ScanVectors(map[int64][]float32{
		source: {1, 0},
		target: {1, 0},
	}, SimilarityPolicy{Threshold: 0.99, TopK: 2})

	for _, neighborhood := range got {
		for _, record := range neighborhood.Records {
			if record.Target == neighborhood.Source {
				t.Errorf("self-pair admitted in %+v", neighborhood)
			}
		}
	}
	if neighborhood := scanTestNeighborhood(t, got, source); len(neighborhood.Records) != 1 || neighborhood.Records[0].Target != target {
		t.Errorf("source neighborhood = %+v, want only target %+v", neighborhood, target)
	}
}

func scanTestNeighborhood(t *testing.T, neighborhoods []SimilarityNeighborhood, source int64) SimilarityNeighborhood {
	t.Helper()
	for _, neighborhood := range neighborhoods {
		if neighborhood.Source == source {
			return neighborhood
		}
	}
	t.Fatalf("source %+v not found in neighborhoods: %#v", source, neighborhoods)
	return SimilarityNeighborhood{}
}
