package palace

// similarity_projection_bound_test.go — split from similarity_projection_test.go
// to stay at or below the 300-line file limit. Exercises Rebuild's own
// 8,000-vector bound against a minimal
// fake View rather than embedding 8,001 real memories through the Store —
// the seam's AcquireView/View mechanics are covered by
// projection_seam_test.go, and this leaf's cap is its own stated bound, not a
// Store-mechanics regression.

import (
	"context"
	"log/slog"
	"testing"
)

type similarityFakeView struct {
	database   string
	generation Generation
	count      int
}

var _ View = (*similarityFakeView)(nil)

func (v *similarityFakeView) Database() string       { return v.database }
func (v *similarityFakeView) Generation() Generation { return v.generation }
func (v *similarityFakeView) MemoryCount() int       { return 0 }
func (v *similarityFakeView) MemoryIDs() []int64     { return nil }
func (v *similarityFakeView) Memory(int64) (Memory, bool) {
	return Memory{}, false
}
func (v *similarityFakeView) EachMemory(context.Context, func(Memory) bool) error { return nil }
func (v *similarityFakeView) EdgeCount() int                                      { return 0 }
func (v *similarityFakeView) OutEdges(int64) []Edge                               { return nil }
func (v *similarityFakeView) InEdges(int64) []Edge                                { return nil }
func (v *similarityFakeView) EachEdge(context.Context, func(Edge) bool) error     { return nil }
func (v *similarityFakeView) VectorCohorts(context.Context) ([]VectorCohortStat, error) {
	return nil, nil
}
func (v *similarityFakeView) EachVector(ctx context.Context, cohort VectorCohort, fn func(id int64, vector []float32, archived bool) bool) error {
	for i := 0; i < v.count; i++ {
		if !fn(int64(i+1), []float32{1, 0}, false) {
			return nil
		}
	}
	return nil
}
func (v *similarityFakeView) Release() {}

func TestSimilarityProjectionAcceptsLargerCohort(t *testing.T) {
	// A zero TopK makes this check linear while still traversing the entire
	// cohort. It detects the former arbitrary 8,000-vector refusal.
	policy := func(context.Context) (SimilarityPolicy, uint64, error) { return SimilarityPolicy{TopK: 0}, 0, nil }
	store := &Store{dir: t.TempDir()}
	defer store.Close()
	projection := NewSimilarityProjection(store, policy, similarityTestCohortReader(2), slog.Default())
	view := &similarityFakeView{database: "big", generation: Generation{Database: "big", Sequence: 1, Digest: "d"}, count: 8001}
	file, _, entries, count, err := projection.buildSimilarityFile(context.Background(), view, similarityTestCohort(2), SimilarityPolicy{TopK: 0})
	if err != nil {
		t.Fatal(err)
	}
	if entries != 0 || count != 8001 {
		t.Fatalf("entries=%d count=%d", entries, count)
	}
	if err := projection.closeSimilarityFile(file); err != nil {
		t.Fatal(err)
	}
}
