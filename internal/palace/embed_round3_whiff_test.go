package palace

// Review findings 4 and 5 on c465cb5 (embed round 3): a caller that stops
// while its configuration read is in flight sees its own stop, not
// config_unavailable; and a fallback query vector that does not fit the run's
// profile is dropped, leaving that query to its lexical and exact-anchor arms.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Finding 4: embedding_http.go and whiff_embedding_reuse.go turned an
// interrupted Authority read into config_unavailable.
func TestInterruptedConfigReadKeepsTheCallersCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"model":"fixture:latest","embeddings":[[1,0]]}`))
	}))
	defer server.Close()
	store, err := Open(context.Background(), t.TempDir(), "fixture", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "fixture:latest", TimeoutSeconds: 10}
	// mode 0 answers; 1 cancels the caller mid-read and fails with a plain error
	// (what an interrupted Authority read returns); 2 fails with the caller alive.
	var mode atomic.Int32
	var cancelCaller atomic.Value
	store.SetEmbeddingConfigReader(func(ctx context.Context) (EmbeddingConfig, error) {
		switch mode.Load() {
		case 1:
			cancelCaller.Load().(context.CancelFunc)()
			<-ctx.Done()
			return EmbeddingConfig{}, errors.New("authority read interrupted")
		case 2:
			return EmbeddingConfig{}, errors.New("authority unreadable")
		}
		return cfg, nil
	})
	call := func(base context.Context, input string, m int32) error {
		ctx, cancel := context.WithCancel(base)
		defer cancel()
		cancelCaller.Store(context.CancelFunc(cancel))
		mode.Store(m)
		defer mode.Store(0)
		_, _, err := store.generateEmbedding(ctx, input)
		return err
	}

	if cause := typedCause(call(context.Background(), "fresh", 1)); cause != "embedding_cancelled" {
		t.Fatalf("cancelled during a fresh embedding's config read: cause %q; want embedding_cancelled", cause)
	}
	if cause := typedCause(call(context.Background(), "fresh", 2)); cause != "config_unavailable" {
		t.Fatalf("a real read failure: cause %q; want config_unavailable", cause)
	}

	whiff := withWhiffEmbeddingCache(context.Background())
	if _, _, err := store.generateEmbedding(whiff, "cached"); err != nil {
		t.Fatal(err)
	}
	if cause := typedCause(call(whiff, "cached", 1)); cause != "embedding_cancelled" {
		t.Fatalf("cancelled during a cache hit's config read: cause %q; want embedding_cancelled", cause)
	}
	if cause := typedCause(call(whiff, "cached", 2)); cause != "config_unavailable" {
		t.Fatalf("a real read failure on a cache hit: cause %q; want config_unavailable", cause)
	}
}

// fallbackRecall is a whiffPinnedRecall whose fallback query batch returns
// fixed vectors under its own profile, as embedWhiffQueries does.
type fallbackRecall struct {
	vectors map[string][]float32
	profile seam.PalaceEmbeddingProfile
}

func (f fallbackRecall) embedWhiffQueries(context.Context, []string) (map[string][]float32, seam.PalaceEmbeddingProfile) {
	return f.vectors, f.profile
}

func (fallbackRecall) recallOnViews(context.Context, ViewSet, []string, seam.RecallOptions, []float32, seam.PalaceEmbeddingProfile) (seam.PalaceRecallPage, error) {
	return seam.PalaceRecallPage{}, nil
}

// Finding 5: whiff_query_vectors.go paired a fallback vector with the run's
// pinned profile without checking its size.
func TestFallbackQueryVectorMustFitTheRunsProfile(t *testing.T) {
	pinned := seam.PalaceEmbeddingProfile{ConfigRevision: 1, Model: "fixture:latest", InputScheme: embeddingInputScheme, Dimensions: 3}
	ctx := withWhiffEmbeddingCache(context.Background())
	rememberWhiffEmbeddings(ctx, []string{"block"}, [][]float32{{1, 0, 0}}, EmbeddingConfig{OllamaURL: "http://x", Model: "fixture:latest"}, pinned)
	queries := []WhiffSegment{{Kind: WhiffSegmentAnchor, Text: "ZX-4471"}}

	wrong := fallbackRecall{vectors: map[string][]float32{"ZX-4471": {1, 0, 0, 0}},
		profile: seam.PalaceEmbeddingProfile{Model: "fixture:latest", InputScheme: embeddingInputScheme, Dimensions: 4}}
	vectors, profile := whiffQueryVectors(ctx, wrong, queries, nil)
	if _, paired := vectors["ZX-4471"]; paired || profile.Dimensions != 3 {
		t.Fatalf("a 4-dimension fallback under a 3-dimension run = %v, %+v; want it dropped and the profile kept", vectors, profile)
	}
	right := fallbackRecall{vectors: map[string][]float32{"ZX-4471": {0, 1, 0}}, profile: pinned}
	if vectors, _ := whiffQueryVectors(ctx, right, queries, nil); len(vectors["ZX-4471"]) != 3 {
		t.Fatalf("a fitting fallback = %v; want it used", vectors)
	}

	// The dropped query still finds its memory through the lexical and
	// exact-anchor arms: recall over held views with no vector.
	f := newWhiffFixture(t, []whiffFixtureMemory{{subject: "rollback plan", content: "ticket ZX-4471 rolls back the deploy"}}, 5)
	views, err := f.store.AcquireViews(context.Background(), []string{"main"})
	if err != nil {
		t.Fatal(err)
	}
	defer views.Release()
	fixtureProfile := seam.PalaceEmbeddingProfile{ConfigRevision: 1, Model: "fixture:latest", InputScheme: embeddingInputScheme, Dimensions: whiffFixtureDims}
	page, err := f.recall.recallOnViews(context.Background(), views, []string{"main"}, seam.RecallOptions{Query: "ZX-4471", Limit: 5}, nil, fixtureProfile)
	if err != nil || len(page.Results) == 0 || page.Results[0].Memory.ID != 1 {
		t.Fatalf("recall with no query vector = %+v, %v; want memory 1 first", page.Results, err)
	}
	t.Logf("no-vector recall: search_method=%s gate=%s results=%d", page.SearchMethod, page.GateReasonCode, len(page.Results))
}
