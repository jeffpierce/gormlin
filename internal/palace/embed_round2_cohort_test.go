package palace

// Gate findings 2 and 6 on 751fbd85f (embed round 2): a vector cohort is the
// model, the input scheme and the returned dimensions, never a digest; and an
// automatic lookup keeps its cached vectors across a configuration edit that
// changes no vector.

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Finding 2: coverage (index_coverage_compute.go) and the cohort projection
// (projection_vectors.go) grouped by the whole struct, digest included, so one
// model's vectors split into a cohort per digest.
func TestVectorCohortsDoNotSplitByDigest(t *testing.T) {
	vector := func(id int64, digest string) *Memory {
		return &Memory{ID: id, Vector: []float32{1, 2, 3}, EmbedModel: "m", EmbedModelVersion: "scheme", EmbedModelDigest: digest}
	}
	snap := &snapshotData{Name: "fixture", Memories: map[int64]*Memory{
		1: vector(1, "sha256:aaaa"), 2: vector(2, "sha256:bbbb"), 3: vector(3, ""),
	}}
	view := newStoreView("fixture", Generation{Database: "fixture", Sequence: 1, Digest: "d1"}, snap, slog.Default())
	defer view.Release()

	stats, err := view.VectorCohorts(context.Background())
	want := VectorCohort{Model: "m", InputScheme: "scheme", Dimensions: 3}
	if err != nil || len(stats) != 1 || stats[0].Cohort != want || stats[0].Memories != 3 {
		t.Fatalf("VectorCohorts = %+v, %v; want one digest-free cohort of 3", stats, err)
	}

	// Unpinned (another model is configured): the three are one other cohort.
	counts, _, _, err := computeIndexCoverage(context.Background(), view, VectorCohort{Model: "other", InputScheme: "scheme", Dimensions: 3})
	if err != nil || len(counts.OtherCohorts) != 1 || counts.OtherCohorts[0].Memories != 3 || counts.OtherCohorts[0].Cohort != want {
		t.Fatalf("coverage other cohorts = %+v, %v; want one cohort of 3", counts.OtherCohorts, err)
	}
	// Pinned to the model with or without a digest: all three are embedded.
	for _, pinned := range []VectorCohort{want, {Model: "m", InputScheme: "scheme", ModelDigest: "sha256:aaaa", Dimensions: 3}} {
		counts, _, _, err = computeIndexCoverage(context.Background(), view, pinned)
		if err != nil || counts.Embedded != 3 || len(counts.OtherCohorts) != 0 {
			t.Fatalf("coverage pinned to %+v = embedded %d, others %+v, %v; want 3 and none", pinned, counts.Embedded, counts.OtherCohorts, err)
		}
	}
	if got := cohortFromProfile(seam.PalaceEmbeddingProfile{Model: "m", InputScheme: "scheme", ModelDigest: "sha256:aaaa", Dimensions: 3}); got != want {
		t.Fatalf("cohortFromProfile = %+v; want the digest dropped", got)
	}
}

// Finding 6, the miss half: after an unrelated configuration edit, an automatic
// lookup's next new text is still embedded (embedding_http.go compared the whole
// pinned configuration and refused it), and its vector joins the same cache.
func TestWhiffLookupSurvivesAnUnrelatedConfigEdit(t *testing.T) {
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"model":"fixture:latest","embeddings":[[%d,1]]}`, posts.Add(1))
	}))
	defer server.Close()
	store, err := Open(context.Background(), t.TempDir(), "fixture", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := EmbeddingConfig{Revision: 4, OllamaURL: server.URL, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 10}
	store.SetEmbeddingConfigReader(func(context.Context) (EmbeddingConfig, error) { return cfg, nil })
	ctx := withWhiffEmbeddingCache(context.Background())

	if _, _, err := store.generateEmbedding(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	cfg.Revision, cfg.TimeoutSeconds = 9, 60
	second, _, err := store.generateEmbedding(ctx, "second")
	if err != nil || posts.Load() != 2 {
		t.Fatalf("new text after an unrelated edit = %v, posts=%d; want it embedded", err, posts.Load())
	}
	again, _, err := store.generateEmbedding(ctx, "second")
	if err != nil || posts.Load() != 2 || !reflectVectorEqual(again, second) {
		t.Fatalf("repeat of that text = %v, posts=%d; want a cache hit", err, posts.Load())
	}
}
