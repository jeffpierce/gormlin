package palace

// similarity_projection_build_test.go - a restamp publishes a new state value
// and never reads or writes the published one while a reader marks it; an
// explicit rebuild never builds beside the background job (start-or-join).

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Restamps publish while readers mark the published state stale and ready, read
// its stamp and its neighbors in a loop. Under -race, copying the published
// state while a reader wrote it (the old restamp) is reported.
func TestSimilarityRestampPublishesNewStateWhileReadersLoad(t *testing.T) {
	ctx := context.Background()
	f := newSimcFixture(t, 4)
	f.projection.stopWrites() // only this test's restamps publish
	a := f.add(t, "a", simcPlane(4, 0, 1, 1))
	f.add(t, "b", simcPlane(4, 0, 1, 0.9))
	f.neighbors(t, a, 0) // the maintained state
	var revision atomic.Uint64
	revision.Store(1)
	f.projection.policy = func(context.Context) (SimilarityPolicy, uint64, error) {
		return f.policy, revision.Load(), nil // a new revision makes the next rebuildHeld a restamp
	}
	f.projection.mu.Lock()
	first := f.projection.built["main"]
	f.projection.mu.Unlock()
	if first == nil || first.corpus == nil {
		t.Fatal("no maintained state to restamp")
	}
	var stop atomic.Bool
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for !stop.Load() {
				f.projection.markStale("main")
				f.projection.Stamp("main")
				f.projection.readNeighborhood("main", a, SimilarityQueryOptions{})
				f.projection.readStats("main")
				f.projection.mu.Lock()
				if b := f.projection.built["main"]; b != nil {
					b.state = ProjectionReady // what markSelectedReady does to the published state
				}
				f.projection.mu.Unlock()
			}
		}(i)
	}
	for i := 0; i < 150; i++ {
		revision.Add(1)
		view, err := f.store.AcquireView(ctx, "main")
		if err != nil {
			t.Fatal(err)
		}
		err = f.projection.rebuildHeld(ctx, view, true)
		view.Release()
		if err != nil {
			t.Fatalf("restamp %d: %v", i, err)
		}
	}
	stop.Store(true)
	wg.Wait()
	f.projection.mu.Lock()
	last := f.projection.built["main"]
	f.projection.mu.Unlock()
	if last == first {
		t.Fatal("restamps published nothing: the published state is still the first value")
	}
	if last.builtUnder.ConfigRevision != revision.Load() {
		t.Fatalf("published revision = %d, want %d", last.builtUnder.ConfigRevision, revision.Load())
	}
	if last.identity == first.identity || last.identity == 0 {
		t.Fatalf("a restamp reused an identity: first %d, last %d", first.identity, last.identity)
	}
}

// An explicit rebuild while a background build runs joins it: one build starts.
func TestSimilarityExplicitRebuildDuringBackgroundBuildIsOneBuild(t *testing.T) {
	ctx := context.Background()
	f := newSimcFixture(t, 4)
	f.projection.stopWrites()
	for i := 0; i < 6; i++ {
		f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i)))
	}
	release, entered := make(chan struct{}), make(chan struct{})
	var once sync.Once
	similarityBuildHold = func(ctx context.Context) error {
		once.Do(func() { close(entered) })
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	t.Cleanup(func() { _ = f.store.Close(); similarityBuildHold = nil })
	job, failure := f.projection.startOrJoin(ctx, "main", "not_built")
	if job == nil || failure != nil {
		t.Fatalf("background start = %v, %v", job, failure)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the background build never reached its scoring step")
	}
	view, err := f.store.AcquireView(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range errs {
		wg.Add(1)
		go func(i int) { defer wg.Done(); errs[i] = f.projection.rebuildExplicit(ctx, view) }(i)
	}
	time.Sleep(100 * time.Millisecond)
	if _, _, builtUnder := f.projection.Stamp("main"); builtUnder.Cohort != (VectorCohort{}) {
		t.Fatal("an explicit rebuild published while the background build was held")
	}
	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("explicit rebuild %d: %v", i, err)
		}
	}
	if got := f.logs.count(`"outcome":"started"`); got != 1 {
		t.Fatalf("builds started = %d, want 1:\n%s", got, f.logs.buf.String())
	}
	if _, state, _ := f.projection.Stamp("main"); state != ProjectionReady {
		t.Fatalf("state after the joined build = %s, want ready", state)
	}
}

// With no job running an explicit rebuild starts one; a failed build is the
// typed refusal inside its backoff, with nothing started.
func TestSimilarityExplicitRebuildStartsOneAndRespectsBackoff(t *testing.T) {
	ctx := context.Background()
	f := newSimcFixture(t, 4)
	f.projection.stopWrites()
	for i := 0; i < 4; i++ {
		f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i)))
	}
	prevMin, prevMax := similarityBackoffMin, similarityBackoffMax
	similarityBackoffMin, similarityBackoffMax = time.Minute, time.Minute
	similarityBuildHold = func(context.Context) error { return errors.New("injected kernel failure") }
	t.Cleanup(func() {
		_ = f.store.Close()
		similarityBuildHold, similarityBackoffMin, similarityBackoffMax = nil, prevMin, prevMax
	})
	view, err := f.store.AcquireView(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	if err := f.projection.rebuildExplicit(ctx, view); err == nil {
		t.Fatal("explicit rebuild of a failing build returned nil")
	}
	for i := 0; i < 5; i++ {
		if err := f.projection.rebuildExplicit(ctx, view); err == nil {
			t.Fatal("explicit rebuild inside the backoff returned nil")
		}
	}
	if got := f.logs.count(`"outcome":"started"`); got != 1 {
		t.Fatalf("builds started = %d, want 1 (the backoff refuses the rest)", got)
	}
	if got := f.logs.count(`"outcome":"refused"`); got != 5 {
		t.Fatalf("refusals logged = %d, want 5", got)
	}
}
