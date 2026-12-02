//go:build !palacescale

package palace

// corpusinc_review2_close_test.go - corpusinc_review attempt 2 (Prime's
// single-flight question on e67925315): what Store.Close does to a recall
// corpus build in flight. The build runs in its own goroutine, on its own
// borrow of the engine, with a context that cannot be cancelled. Held at the
// authority-exclusion gate (gatedExclusion, recall_corpus_flight_test.go)
// after its only caller gave up, the Store is closed: Close must return
// without waiting for the build; the build then finishes on its own borrow,
// reads no released View (the Store logs projection_view_released at WARN
// if it does), lands its flight and leaves no goroutine behind. The second
// test does the same without a gate over a database big enough that the
// build takes a visible time (GORMLIN_CR2_CLOSE_N memories, default 2000).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func cr2FlightCount(svc *RecallService) int {
	svc.corpora.mu.Lock()
	defer svc.corpora.mu.Unlock()
	return len(svc.corpora.flights)
}

func cr2WaitLanded(t *testing.T, svc *RecallService, within time.Duration) time.Duration {
	started := time.Now()
	for cr2FlightCount(svc) != 0 {
		if time.Since(started) > within {
			t.Fatalf("the build in flight never landed within %v", within)
		}
		time.Sleep(time.Millisecond)
	}
	return time.Since(started)
}

func cr2Settle(t *testing.T, before int) int {
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	return runtime.NumGoroutine()
}

func cr2CloseStore(t *testing.T, memories, words int) (*Store, *syncBuffer) {
	ctx := context.Background()
	storeLogs := &syncBuffer{}
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.NewTextHandler(storeLogs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() }) // a second Close is a no-op
	for i := range memories {
		content := strings.Repeat(fmt.Sprintf("kanto%d route_%d PKMN-%d pokedex:%d charizard ", i%97, i%13, i, i), 1+words/5)
		if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("close-%d", i), Database: "main",
			Action: "save", Memory: seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("squirtle %d", i), Content: content}}); err != nil {
			t.Fatal(err)
		}
	}
	return store, storeLogs
}

func TestCorpusincReview2CloseDoesNotWaitForAGatedBuild(t *testing.T) {
	store, storeLogs := cr2CloseStore(t, 60, 20)
	logs := &syncBuffer{}
	gate := &gatedExclusion{inner: NewAuthorityProjection(store, slog.New(slog.DiscardHandler)), entered: make(chan struct{}, 4), release: make(chan struct{})}
	svc := NewRecallService(store, nil, nil, gate, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	active := recallNormalized{Filter: RecallPoolFilter{Archive: "active"}, Intent: AuthorityIntentCurrent}
	before := runtime.NumGoroutine()
	callerCtx, giveUp := context.WithCancel(context.Background())
	view, err := store.AcquireView(callerCtx, "main")
	if err != nil {
		t.Fatal(err)
	}
	key := recallCorpusKeyFor(view, active, seam.PalaceEmbeddingProfile{})
	out := make(chan error, 1)
	go func() {
		_, _, err := svc.recallCorpusFor(callerCtx, view, active, seam.PalaceEmbeddingProfile{}, svc.log)
		out <- err
	}()
	<-gate.entered
	giveUp()
	if err := <-out; !errors.Is(err, context.Canceled) {
		t.Fatalf("the caller that gave up got %v", err)
	}
	view.Release()
	closing := time.Now()
	closeErr := store.Close()
	closeTook := time.Since(closing)
	inFlight := cr2FlightCount(svc)
	close(gate.release)
	landed := cr2WaitLanded(t, svc, 10*time.Second)
	after := cr2Settle(t, before)
	held := svc.corpora.get(key)
	text := logs.String()
	t.Logf("Close returned in %v (err %v) with %d build(s) in flight; the build landed %v after the gate opened; retained after Close: %v; goroutines %d before, %d after; rebuilt lines %d, build-failed lines %d",
		closeTook, closeErr, inFlight, landed, held != nil, before, after, strings.Count(text, `msg="recall corpus rebuilt"`),
		strings.Count(text, `msg="recall corpus build failed"`))
	if closeErr != nil || closeTook > 5*time.Second || inFlight != 1 {
		t.Fatalf("Close: err %v after %v, %d builds in flight while it ran (want 1, still gated)", closeErr, closeTook, inFlight)
	}
	if strings.Contains(storeLogs.String(), CauseProjectionViewReleased) {
		t.Fatalf("the build read a released View:\n%s", storeLogs.String())
	}
	if after > before {
		t.Fatalf("%d goroutines after the build landed, %d before it started", after, before)
	}
	if held == nil && !strings.Contains(text, `msg="recall corpus build failed"`) {
		t.Fatalf("the build neither retained its corpus nor logged its failure:\n%s", tail(text, 2000))
	}
}

func TestCorpusincReview2CloseDuringALongBuild(t *testing.T) {
	cr2Heavy(t)
	n := cr2Env("GORMLIN_CR2_CLOSE_N", 1500)
	store, storeLogs := cr2CloseStore(t, n, 60)
	cr2CloseDuringBuild(t, store, storeLogs, "main", n)
}

// TestCorpusincReview2CloseDuringABuildAtScale is the same over a copy of
// the scale harness's seed (GORMLIN_CR2_CLOSE_SEED, e.g. its seed-v1-N30000:
// 30,000 pokedex memories, a ~7-12 s cold build); it skips without one.
func TestCorpusincReview2CloseDuringABuildAtScale(t *testing.T) {
	seed := os.Getenv("GORMLIN_CR2_CLOSE_SEED")
	if seed == "" {
		t.Skip("set GORMLIN_CR2_CLOSE_SEED to a scale harness seed directory")
	}
	dir := t.TempDir()
	entries, err := os.ReadDir(seed)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if raw, err := os.ReadFile(filepath.Join(seed, e.Name())); err != nil || os.WriteFile(filepath.Join(dir, e.Name()), raw, 0o600) != nil {
			t.Fatalf("copy %s: %v", e.Name(), err)
		}
	}
	storeLogs := &syncBuffer{}
	store, err := Open(context.Background(), dir, "scale_personal", slog.New(slog.NewTextHandler(storeLogs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	view, err := store.AcquireView(context.Background(), "pokedex")
	if err != nil {
		t.Fatal(err)
	}
	n := view.MemoryCount()
	view.Release()
	cr2CloseDuringBuild(t, store, storeLogs, "pokedex", n)
}

func cr2CloseDuringBuild(t *testing.T, store *Store, storeLogs *syncBuffer, db string, n int) {
	logs := &syncBuffer{}
	authority := NewAuthorityProjection(store, slog.New(slog.DiscardHandler))
	svc := NewRecallService(store, nil, authority, authority, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := svc.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: db, RecallOptions: seam.RecallOptions{Query: "charizard kanto", Archive: "active", Limit: 5}})
	gaveUp := time.Since(started)
	inFlight := cr2FlightCount(svc)
	closing := time.Now()
	closeErr := store.Close()
	closeTook := time.Since(closing)
	stillInFlight := cr2FlightCount(svc)
	landed := cr2WaitLanded(t, svc, 5*time.Minute)
	after := cr2Settle(t, before)
	t.Logf("%d memories: the recall gave up after %v (%v) with %d build(s) in flight; Close returned in %v (err %v) with %d still in flight; the build landed %v after Close returned; goroutines %d before, %d after; rebuilt %d, failed %d",
		n, gaveUp, err, inFlight, closeTook, closeErr, stillInFlight, landed, before, after,
		strings.Count(logs.String(), `msg="recall corpus rebuilt"`), strings.Count(logs.String(), `msg="recall corpus build failed"`))
	if closeErr != nil || strings.Contains(storeLogs.String(), CauseProjectionViewReleased) || after > before {
		t.Fatalf("Close err %v; store log %s; goroutines %d -> %d", closeErr, storeLogs.String(), before, after)
	}
}
