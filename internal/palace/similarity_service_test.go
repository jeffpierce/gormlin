package palace

// similarity_service_test.go — split from similarity_projection_test.go to
// stay at or below the 300-line file limit. Exercises
// SimilarityService request validation and the freshness=current /
// freshness=stamped behavior against a real Store fixture (fixture helpers
// live in similarity_projection_test.go, same package).

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSimilarityServiceValidation(t *testing.T) {
	ctx := context.Background()
	store := similarityTestOpenStore(t)
	projection := NewSimilarityProjection(store, nil, similarityTestCohortReader(2), slog.Default())
	service := NewSimilarityService(store, projection)

	cases := []struct {
		name string
		req  seam.PalaceSimilarityNeighborsRequest
	}{
		{name: "empty database", req: seam.PalaceSimilarityNeighborsRequest{MemoryID: 1}},
		{name: "non-positive memory_id", req: seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := service.SimilarityNeighbors(ctx, tc.req); err == nil {
				t.Fatalf("%s: request was accepted, want a refusal", tc.name)
			}
		})
	}
}

func TestSimilarityServiceClampsNeighborsLimit(t *testing.T) {
	ctx := context.Background()
	store := similarityTestOpenStore(t)
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	projection := NewSimilarityProjection(store, nil, similarityTestCohortReader(2), log)
	service := NewSimilarityService(store, projection)
	_, err := service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: 1, Limit: 101})
	if err != nil {
		t.Fatalf("similarity neighbors with oversized limit: %v", err)
	}
	if !strings.Contains(logs.String(), "requested_limit=101") || !strings.Contains(logs.String(), "applied_limit=100") {
		t.Fatalf("limit clamp was not logged: %s", logs.String())
	}
}

func TestSimilarityServiceNeighborsEmptyBeforeRebuild(t *testing.T) {
	ctx := context.Background()
	store := similarityTestOpenStore(t)
	a := similarityTestSaveMemory(t, store, "main", "save-a", "a")
	// A vector, so "ready" is the built projection's state: a memory with no
	// vector now reads "pending" with cause vector_pending (Prime ruling R2).
	similarityTestSetVector(t, store, "main", a, []float32{1, 0})
	projection := NewSimilarityProjection(store, nil, similarityTestCohortReader(2), slog.Default())
	service := NewSimilarityService(store, projection)

	reply, err := service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: a, Freshness: seam.PalaceSimilarityFreshnessStamped})
	if err != nil {
		t.Fatalf("neighbors before any rebuild: %v", err)
	}
	if reply.State != string(ProjectionEmpty) || len(reply.Records) != 0 {
		t.Fatalf("neighbors before any rebuild = %+v, want empty state with no records", reply)
	}

	// freshness=current must build it from nothing.
	reply, err = service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: a, Freshness: seam.PalaceSimilarityFreshnessCurrent})
	if err != nil {
		t.Fatalf("neighbors current freshness: %v", err)
	}
	if reply.State != string(ProjectionReady) {
		t.Fatalf("neighbors current freshness = %+v, want ready after the implicit rebuild", reply)
	}
}
