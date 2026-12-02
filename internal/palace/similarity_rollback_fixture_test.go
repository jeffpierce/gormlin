//go:build !palacescale

package palace

// similarity_rollback_fixture_test.go — the rollback witness for the saved
// similarity copy (gormlin_bugs:580). Env-gated; nothing runs by default.
//
//  1. GORMLIN_SIMSCALE_FIXTURE=<empty dir>: this build writes <dir>/clean, a
//     Palace with 12 embedded memories whose similarity state was built and
//     saved by Close (.gormlin-similarity-tmp/saved/main.simproj).
//  2. An earlier build opens a COPY of it, builds its own similarity state,
//     writes (a new embedded memory, one changed vector) and closes
//     (testdata/simscale_rollback_witness.go.txt).
//  3. GORMLIN_SIMSCALE_ROLLFORWARD=<that copy>: this build opens it again: the
//     saved copy is caught up row by row and equals a fresh all-pairs build.

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSimilaritySavedRollbackFixture(t *testing.T) {
	root := os.Getenv("GORMLIN_SIMSCALE_FIXTURE")
	if root == "" {
		t.Skip("set GORMLIN_SIMSCALE_FIXTURE to an empty directory to write the similarity rollback fixture")
	}
	ctx := context.Background()
	dir := filepath.Join(root, "clean")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := 0; i < 12; i++ {
		id := similarityTestSaveMemory(t, store, "main", fmt.Sprintf("fixture-%d", i), fmt.Sprintf("pokemon %d", i))
		similarityTestSetVector(t, store, "main", id, simcPlane(4, i%2, 2+i%2, 0.95-0.02*float64(i)))
		ids = append(ids, id)
	}
	projection := NewSimilarityProjection(store, nil, similarityTestCohortReader(4), slog.Default())
	reply, err := NewSimilarityService(store, projection).SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{
		Database: "main", MemoryID: ids[0], Limit: 50, Freshness: seam.PalaceSimilarityFreshnessCurrent})
	if err != nil || reply.State != string(ProjectionReady) {
		t.Fatalf("build: %+v %v", reply, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(dir, similarityTemporaryDirName, similaritySavedDir, "main.simproj")
	info, err := os.Stat(saved)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fixture %s: %d memories, neighbors of %d = %d, saved copy %s (%d bytes)", dir, len(ids), ids[0], len(reply.Records), saved, info.Size())
}

func TestSimilaritySavedRollForward(t *testing.T) {
	dir := os.Getenv("GORMLIN_SIMSCALE_ROLLFORWARD")
	if dir == "" {
		t.Skip("set GORMLIN_SIMSCALE_ROLLFORWARD to a Palace an earlier build wrote after this build saved its similarity copy")
	}
	ctx := context.Background()
	logs := &simcLogBuffer{}
	store, err := Open(ctx, dir, "main", slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	projection := NewSimilarityProjection(store, nil, similarityTestCohortReader(4), slog.New(slog.NewJSONHandler(logs, nil)))
	reply, err := NewSimilarityService(store, projection).SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{
		Database: "main", MemoryID: 1, Limit: 50, Freshness: seam.PalaceSimilarityFreshnessCurrent})
	if err != nil || reply.State != string(ProjectionReady) {
		t.Fatalf("read: %+v %v", reply, err)
	}
	view, err := store.AcquireView(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	corpus, err := newSimilarityCorpus(ctx, view, similarityTestCohort(4), false)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := similarityBuildInMemory(ctx, corpus, DefaultSimilarityPolicy())
	projection.mu.Lock()
	got := projection.built["main"].neighbors
	projection.mu.Unlock()
	equivCompare(t, "rolled forward", got, want.neighbors)
	logs.mu.Lock()
	text := logs.buf.String()
	logs.mu.Unlock()
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "projection_load") || strings.Contains(line, "projection_rebuild") || strings.Contains(line, "projection_build") {
			t.Logf("log: %s", line)
		}
	}
	t.Logf("rolled forward: %d memories in the cohort, %d lists equal to a fresh all-pairs build", len(corpus.ids), len(want.neighbors))
}
