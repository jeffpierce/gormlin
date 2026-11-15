package palace

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type denseDenyNetwork struct{}

func (denseDenyNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("network forbidden in dense recall fixture")
}

func denyDenseFixtureNetwork(t *testing.T) {
	t.Helper()
	priorTransport := http.DefaultTransport
	http.DefaultTransport = denseDenyNetwork{}
	t.Cleanup(func() { http.DefaultTransport = priorTransport })
}

// Valid finite float32 vectors must remain scoreable even when their products
// would overflow or underflow in float32. Exercise the actual View cohort gate
// and candidate ordering, not just the arithmetic helpers.
func TestDenseCandidatesExtremeFiniteVectors(t *testing.T) {
	denyDenseFixtureNetwork(t)
	max := float32(math.MaxFloat32)
	min := float32(math.SmallestNonzeroFloat32)
	memories := []*Memory{
		denseTestMemory(1, "large", []float32{max, 0}),
		denseTestMemory(2, "small", []float32{min, 0}),
		denseTestMemory(3, "orthogonal", []float32{0, max}),
		denseTestMemory(4, "opposite", []float32{-max, 0}),
		denseTestMemory(5, "invalid", []float32{float32(math.Inf(1)), 0}),
		denseTestMemory(6, "zero", []float32{0, 0}),
		denseTestMemory(7, "wrong dimensions", []float32{1, 0, 0}),
	}
	view := denseTestView(memories...)
	defer view.Release()
	pool := make(map[int64]Memory, len(memories))
	for _, memory := range memories {
		pool[memory.ID] = *memory
	}
	for _, query := range [][]float32{{max, 0}, {min, 0}} {
		report, err := DenseCandidates(context.Background(), view, denseTestCohort, pool, query, len(pool))
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Candidates) != 4 {
			t.Fatalf("query %v: got %d candidates, want 4", query, len(report.Candidates))
		}
		for i, want := range []struct {
			id    int64
			score float64
		}{{1, 1}, {2, 1}, {3, 0}, {4, -1}} {
			got := report.Candidates[i]
			if got.ID != want.id || math.IsNaN(got.RawCosine) || math.IsInf(got.RawCosine, 0) || math.Abs(got.RawCosine-want.score) > 1e-12 {
				t.Errorf("query %v candidate %d = %+v, want ID %d score %v", query, i, got, want.id, want.score)
			}
		}
	}
}

func TestDenseCandidatesRejectInvalidQuery(t *testing.T) {
	denyDenseFixtureNetwork(t)
	memory := denseTestMemory(1, "test", []float32{1, 0})
	view := denseTestView(memory)
	defer view.Release()
	pool := map[int64]Memory{1: *memory}
	for _, query := range [][]float32{{1, 0, 0}, {1}, {float32(math.NaN()), 0}, {float32(math.Inf(1)), 0}} {
		report, err := DenseCandidates(context.Background(), view, denseTestCohort, pool, query, 2)
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "recall_query_vector_invalid" || len(report.Candidates) != 0 {
			t.Errorf("query %v: got %+v, error %v; want typed invalid-vector refusal", query, report, err)
		}
	}
}

type malformedDenseView struct {
	View
	vector []float32
}

func (v malformedDenseView) EachVector(_ context.Context, _ VectorCohort, f func(int64, []float32, bool) bool) error {
	f(1, v.vector, false)
	return nil
}

func TestDenseCandidatesRejectMalformedViewVector(t *testing.T) {
	denyDenseFixtureNetwork(t)
	memory := denseTestMemory(1, "test", []float32{1, 0})
	base := denseTestView(memory)
	defer base.Release()
	pool := map[int64]Memory{1: *memory}
	for _, vector := range [][]float32{{1}, {1, 0, 0}, {float32(math.NaN()), 0}} {
		view := malformedDenseView{View: base, vector: vector}
		report, err := DenseCandidates(context.Background(), view, denseTestCohort, pool, []float32{1, 0}, 2)
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "recall_cohort_vector_invalid" || len(report.Candidates) != 0 {
			t.Errorf("vector %v: got %+v, error %v; want typed view failure", vector, report, err)
		}
	}
}

type invalidRecallEmbedder struct {
	vector     []float32
	dimensions int
}

func (e invalidRecallEmbedder) EmbedRecallQuery(context.Context, string) ([]float32, seam.PalaceEmbeddingProfile, error) {
	return e.vector, seam.PalaceEmbeddingProfile{Model: "test-model", InputScheme: "text", ModelDigest: "digest-1", Dimensions: e.dimensions}, nil
}

func TestRecallInvalidEmbedderDegradesToLexical(t *testing.T) {
	denyDenseFixtureNetwork(t)
	store, ctx := recallTestStore(t)
	for _, embedder := range []invalidRecallEmbedder{
		{vector: []float32{1, 2, 3}, dimensions: 2},
		{vector: []float32{float32(math.NaN()), 0}, dimensions: 2},
		{vector: []float32{float32(math.Inf(1)), 0}, dimensions: 2},
		{vector: []float32{0, 0}, dimensions: 2},
	} {
		service := NewRecallService(store, embedder, nil, nil, slog.Default())
		page, err := service.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: seam.RecallOptions{Query: "rendering pipeline", Limit: 10}})
		if err != nil {
			t.Fatal(err)
		}
		if page.Degradation == nil || page.Degradation.Mode != seam.PalaceRecallDegradedNoEmbedding || page.SearchMethod != "keyword" || !recallContainsSubject(page, "roadmap rendering pipeline") {
			t.Errorf("invalid embedding %v: expected explicit degraded lexical recall, got %+v", embedder.vector, page)
		}
	}
}
