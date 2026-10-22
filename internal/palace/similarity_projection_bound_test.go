package palace

// similarity_projection_bound_test.go — split from similarity_projection_test.go
// to stay at or below CLAUDE.md's 300-line file size. Exercises Rebuild's own
// 8,000-vector bound (palace-similarity.v1.md, "Bounds") against a minimal
// fake View rather than embedding 8,001 real memories through the Store —
// the seam's AcquireView/View mechanics are covered by
// projection_seam_test.go, and this leaf's cap is its own stated bound, not a
// Store-mechanics regression.

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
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

func TestSimilarityProjectionRebuildBoundExceeded(t *testing.T) {
	projection := NewSimilarityProjection(nil, nil, similarityTestCohortReader(2), slog.Default())
	view := &similarityFakeView{database: "big", generation: Generation{Database: "big", Sequence: 1, Digest: "d"}, count: similarityMaxCohortVectors + 1}
	err := projection.Rebuild(context.Background(), view)
	if err == nil {
		t.Fatal("a cohort over the 8,000-vector bound was accepted")
	}
	typed, ok := err.(seam.TypedError)
	if !ok || typed.UnderlyingCause.Type != CauseProjectionBoundExceeded {
		t.Fatalf("bound-exceeded error = %v, want cause %s", err, CauseProjectionBoundExceeded)
	}
	if _, state, _ := projection.Stamp("big"); state != ProjectionEmpty {
		t.Fatalf("state after a refused rebuild = %s, want empty (nothing partial published)", state)
	}
}
