package palace

// simc_review_loglevel_test.go — review of 8eb4d84e9 (D1, D2; gormlin:284,
// jeff:215). D1: a write racing a publish is DEBUG, never WARN; a real failure
// inside the incremental update is counted once per outage (exactly one WARN).
// D2: failed embedding jobs left by an earlier process are re-armed at INFO;
// the WARN comes with the first failure this process observes. Each test fails
// on 8eb4d84e9.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const simcProjectionMsg = `"msg":"palace similarity projection"`

// simcRacingCohort writes a vector the first time it is called after arm is
// set: inside rebuildHeld, after the held View was taken, so the publish
// finds the generation moved (ERR-GENERATION-STALE).
func simcRacingCohort(t *testing.T, f *simcFixture, arm *atomic.Bool, target *atomic.Int64, dims int) SimilarityCohortReader {
	inner := similarityTestCohortReader(dims)
	return func(ctx context.Context) (VectorCohort, error) {
		if arm.CompareAndSwap(true, false) {
			similarityTestSetVector(t, f.store, "main", target.Load(), simcPlane(dims, 0, 2, 0.8))
		}
		return inner(ctx)
	}
}

func TestSimilarityPublishRaceIsDebugNotWarn(t *testing.T) {
	f := newSimcFixture(t, 4)
	f.projection.stopWrites() // only this test's own attempt runs
	var arm atomic.Bool
	var target atomic.Int64
	f.projection.cohort = simcRacingCohort(t, f, &arm, &target, 4)
	a := f.add(t, "a", simcPlane(4, 0, 1, 1))
	b := f.add(t, "b", simcPlane(4, 0, 1, 0.9))
	target.Store(b)
	f.neighbors(t, a, 0) // build the maintained state
	similarityTestSetVector(t, f.store, "main", a, simcPlane(4, 0, 1, 0.99))
	view, err := f.store.AcquireView(context.Background(), "main")
	if err != nil {
		t.Fatal(err)
	}
	arm.Store(true)
	err = f.projection.rebuildHeld(context.Background(), view, true)
	view.Release()
	if !similarityIsStale(err) {
		t.Fatalf("racing write: err = %v, want ERR-GENERATION-STALE", err)
	}
	if got := f.logs.count(`"outcome":"superseded"`); got != 1 {
		t.Fatalf("superseded DEBUG lines = %d, want 1", got)
	}
	f.neighbors(t, b, 0) // converges
	if warns := simcCountLines(f.logs, simcProjectionMsg, `"level":"WARN"`); warns != 0 {
		t.Fatalf("a write racing a publish logged %d WARN, want 0:\n%s", warns, f.logs.buf.String())
	}
}

// 60 writes while current reads run: no WARN, and the state converges.
func TestSimilarityWriteBurstLogsNoWarn(t *testing.T) {
	f := newSimcFixture(t, 4)
	var ids []int64
	for i := 0; i < 12; i++ {
		ids = append(ids, f.add(t, fmt.Sprintf("m%d", i), simcPlane(4, i%2*2, 1+i%2*2, 0.99-float64(i)*0.02)))
	}
	f.neighbors(t, ids[0], 0)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 60; i++ {
			similarityTestSetVector(t, f.store, "main", ids[i%len(ids)], simcPlane(4, i%3, 3, 0.7+float64(i%7)*0.04))
			time.Sleep(5 * time.Millisecond)
		}
	}()
	for reading := true; reading; {
		select {
		case <-done:
			reading = false
		default:
			f.neighbors(t, ids[1], 0)
		}
	}
	f.neighbors(t, ids[1], 0)
	time.Sleep(2 * similarityWriteSettle)
	if warns := simcCountLines(f.logs, simcProjectionMsg, `"level":"WARN"`); warns != 0 {
		t.Fatalf("a 60-write burst logged %d WARN, want 0", warns)
	}
}

// simcFaultView fails the vector scan, the incremental update's first step.
type simcFaultView struct {
	View
	err error
}

func (v simcFaultView) EachVector(context.Context, VectorCohort, func(int64, []float32, bool) bool) error {
	return v.err
}

func TestSimilarityIncrementalFailureWarnsOncePerOutage(t *testing.T) {
	f := newSimcFixture(t, 4)
	f.projection.stopWrites() // the hook's own success would end the outage early
	a := f.add(t, "a", simcPlane(4, 0, 1, 1))
	f.add(t, "b", simcPlane(4, 0, 1, 0.9))
	f.neighbors(t, a, 0)
	similarityTestSetVector(t, f.store, "main", a, simcPlane(4, 0, 1, 0.95))
	for i := 0; i < 5; i++ {
		view, err := f.store.AcquireView(context.Background(), "main")
		if err != nil {
			t.Fatal(err)
		}
		err = f.projection.rebuildHeld(context.Background(), simcFaultView{View: view, err: errors.New("vector scan failed")}, true)
		view.Release()
		if err == nil {
			t.Fatal("the induced failure did not fail")
		}
	}
	f.neighbors(t, a, 0)
	warns := simcCountLines(f.logs, simcProjectionMsg, `"level":"WARN"`)
	pending := simcCountLines(f.logs, simcProjectionMsg, `"level":"INFO"`, `"outcome":"pending"`, `"stage":"unavailable"`)
	recovered := simcCountLines(f.logs, simcProjectionMsg, `"level":"INFO"`, `"outcome":"recovered"`)
	if warns != 1 || pending != 4 || recovered != 1 {
		t.Fatalf("5 failed incremental updates: %d WARN (want 1), %d INFO pending (want 4), %d recovered (want 1)", warns, pending, recovered)
	}
}

// simcRestartWithFailedJob leaves one failed automatic embedding in a closed
// Store, then reopens it with the embedder up or down and returns the new
// process's log and IndexService.
func simcRestartWithFailedJob(t *testing.T, upAfter bool) (*simcLogBuffer, *IndexService, *Store, int64) {
	backoff := autoEmbedRetryBackoff
	autoEmbedRetryBackoff = []time.Duration{40 * time.Millisecond}
	t.Cleanup(func() { autoEmbedRetryBackoff = backoff })
	var up atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"test-embed:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		case r.URL.Path == "/api/embed" && up.Load():
			fmt.Fprint(w, `{"model":"test-embed:latest","embeddings":[[0.6,0.8,0.0]]}`)
		default:
			http.Error(w, "embedder down", http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(server.Close)
	ctx, dir := context.Background(), t.TempDir()
	config := EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "test-embed:latest", TimeoutSeconds: 5}
	first, err := Open(ctx, dir, "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	first.ConfigureEmbedding(config)
	owner := NewIndexService(ctx, first)
	stuck := similarityTestSaveMemory(t, first, "main", "save-stuck", "stuck")
	simcWaitAutoEmbed(t, first, stuck, "failed")
	_ = owner.Close()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	up.Store(upAfter)
	logs := &simcLogBuffer{}
	store, err := Open(ctx, dir, "main", slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.ConfigureEmbedding(config)
	owner = NewIndexService(ctx, store)
	t.Cleanup(func() { _ = owner.Close() })
	return logs, owner, store, stuck
}

// Prime steer (b): Close stops the armed retry timers of both the automatic
// embedding retry and the similarity write hook.
func TestCloseStopsRetryTimers(t *testing.T) {
	backoff := autoEmbedRetryBackoff
	autoEmbedRetryBackoff = []time.Duration{time.Hour}
	t.Cleanup(func() { autoEmbedRetryBackoff = backoff })
	f := newSimcFixture(t, 4)
	owner := NewIndexService(context.Background(), f.store)
	owner.scheduleAutoRetry("main", "embedding_failed", true)
	f.projection.catchUpFailed("main", "projection_incremental", "unavailable", time.Now(), errors.New("induced"))
	_ = owner.Close()
	_ = f.projection.Close()
	if r := owner.autoRetry["main"]; r == nil || r.timer != nil {
		t.Fatalf("automatic embedding retry timer after Close = %+v, want stopped", r)
	}
	if n := len(f.projection.writes.retry); n != 0 {
		t.Fatalf("%d similarity retry timers armed after Close", n)
	}
}

const simcRetryMsg = `"msg":"palace automatic embedding retry"`

func TestAutoEmbedRearmAtOpenIsInfoWhenEmbedderIsUp(t *testing.T) {
	logs, _, store, stuck := simcRestartWithFailedJob(t, true)
	simcWaitAutoEmbed(t, store, stuck, "indexed")
	if got := simcCountLines(logs, simcRetryMsg, `"level":"INFO"`, `"cause":"failed_before_open"`); got != 1 {
		t.Fatalf("INFO re-arm lines = %d, want 1", got)
	}
	if warns := simcCountLines(logs, `"level":"WARN"`); warns != 0 {
		t.Fatalf("restart with the embedder up logged %d WARN, want 0:\n%s", warns, logs.buf.String())
	}
}

func TestAutoEmbedRearmAtOpenWarnsOnceWhenEmbedderIsDown(t *testing.T) {
	logs, owner, _, _ := simcRestartWithFailedJob(t, false)
	deadline := time.Now().Add(10 * time.Second)
	for simcCountLines(logs, simcRetryMsg, `"outcome":"requeued"`) < 3 {
		if time.Now().After(deadline) {
			t.Fatal("the re-armed retry never ran three times")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if warns := simcCountLines(logs, simcRetryMsg, `"level":"WARN"`); warns != 1 {
		t.Fatalf("restart with the embedder down logged %d WARN, want 1:\n%s", warns, logs.buf.String())
	}
	_ = owner.Close()
	owner.mu.Lock()
	defer owner.mu.Unlock()
	for database, r := range owner.autoRetry {
		if r.timer != nil {
			t.Fatalf("retry timer of %s still armed after Close", database)
		}
	}
}
