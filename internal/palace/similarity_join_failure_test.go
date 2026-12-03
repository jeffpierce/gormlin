package palace

// similarity_join_failure_test.go - the simscale join's integration checks on
// the retained build failure (similarity_async_retain.go) and on the read's
// own answer state: Discard forgets a retained failure; a graph read answers
// the failure's typed cause at once (it goes through startOrJoin, not
// startJob); a stamped read reports the state its own comparison found, not a
// stale word left on the published state. Real temporary Stores.

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func simcSix(t *testing.T) (*simcFixture, int64) {
	t.Helper()
	f := newSimcFixture(t, 4)
	var first int64
	for i := 0; i < 6; i++ {
		id := f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i)))
		if i == 0 {
			first = id
		}
	}
	return f, first
}

func simcCurrentNeighbors(f *simcFixture, id int64) (seam.PalaceSimilarityNeighborsReply, error) {
	return f.service.SimilarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{
		Database: "main", MemoryID: id, Limit: 50, Freshness: seam.PalaceSimilarityFreshnessCurrent})
}

// Discard drops the database's state; an old failure must go with it, or the
// discarded database keeps answering it (and refusing to build) until the backoff.
func TestSimilarityDiscardForgetsARetainedFailure(t *testing.T) {
	f, first := simcSix(t)
	simcFailBuilds(t, f) // backoff one minute
	_, _ = simcCurrentNeighbors(f, first)
	simcWaitErrors(t, f, 1)
	if reply, err := simcCurrentNeighbors(f, first); err != nil || reply.Degradation == nil || reply.Degradation.Phase != "failed" {
		t.Fatalf("before Discard a read = %+v (%v), want the retained failure", reply.Degradation, err)
	}
	f.projection.Discard("main")
	if simcFailureOf(f.projection) != nil || f.logs.count(`"outcome":"failure_forgotten"`) != 1 {
		t.Fatalf("after Discard: failure retained %v, failure_forgotten lines %d (want none, 1)",
			simcFailureOf(f.projection) != nil, f.logs.count(`"outcome":"failure_forgotten"`))
	}
	similarityBuildHold = nil // the next build succeeds
	reply, err := simcCurrentNeighbors(f, first)
	if err != nil || (reply.Degradation != nil && reply.Degradation.Phase == "failed") {
		t.Fatalf("first read after Discard = %+v (%v), want a fresh build, not the old failure", reply.Degradation, err)
	}
	simcWaitReady(t, f.projection, f.store)
	if n := f.logs.count(`"outcome":"started"`); n != 2 {
		t.Fatalf("builds started = %d, want 2 (the failed one and the fresh one after Discard)", n)
	}
	t.Logf("after Discard: failure_forgotten INFO lines %d, builds started %d, state ready", f.logs.count(`"outcome":"failure_forgotten"`), 2)
}

// A graph read (derived similar edges) inside a failure's backoff answers the
// failure's typed cause and operation at once, starts nothing, logs no ERROR.
func TestSimilarityGraphReadAfterFailedBuildAnswersTheCause(t *testing.T) {
	f, first := simcSix(t)
	simcFailBuilds(t, f)
	ctx := context.Background()
	query := seam.PalaceGraphQuery{Database: "main", MemoryID: first, Direction: "both", Limit: 25}
	if _, err := f.store.QueryGraph(ctx, query); err != nil {
		t.Fatal(err)
	}
	simcWaitErrors(t, f, 1)
	failed := simcFailureOf(f.projection)
	if failed == nil {
		t.Fatal("no failure retained")
	}
	var slowest time.Duration
	for i := 0; i < 50; i++ {
		started := time.Now()
		page, err := f.store.QueryGraph(ctx, query)
		elapsed := time.Since(started)
		slowest = max(slowest, elapsed)
		b := page.SimilarityBuild
		if err != nil || elapsed > 50*time.Millisecond || page.DerivedState != failed.cause || b == nil ||
			b.Phase != "failed" || b.OperationID != failed.operationID || b.Cause != failed.cause {
			t.Fatalf("graph read %d after the failure = %s, derived_state %q, %+v (%v), want %q from %s at once",
				i, elapsed, page.DerivedState, b, err, failed.cause, failed.operationID)
		}
	}
	if started, errs := f.logs.count(`"outcome":"started"`), f.logs.count(`"level":"ERROR"`); started != 1 || errs != 1 {
		t.Fatalf("builds started %d, ERROR lines %d, want 1 and 1", started, errs)
	}
	t.Logf("50 graph reads after failed build %s: slowest %s, derived_state %q, builds started 1, ERROR lines 1", failed.operationID, slowest, failed.cause)
}

// The published state may say stale at the current generation and revision
// (forced here: no production path publishes that, publishMaintained stamps
// the older generation or revision it marks stale). A stamped read reports
// what its own comparison found: ready.
func TestSimilarityStampedReadReportsItsOwnComparison(t *testing.T) {
	f, first := simcSix(t)
	f.neighbors(t, first, 0)
	simcWaitReady(t, f.projection, f.store)
	f.projection.stopWrites()
	f.projection.markStale("main")
	ctx := context.Background()
	neighbors, err := f.service.SimilarityNeighbors(ctx, seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: first, Limit: 50})
	if err != nil || neighbors.State != string(ProjectionReady) {
		t.Fatalf("stamped neighbors at the current generation = %q (%v), want ready", neighbors.State, err)
	}
	stats, err := f.service.SimilarityStats(ctx, seam.PalaceSimilarityStatsRequest{Database: "main"})
	if err != nil || stats.State != string(ProjectionReady) {
		t.Fatalf("stamped stats at the current generation = %q (%v), want ready", stats.State, err)
	}
	if _, state, _ := f.projection.Stamp("main"); state != ProjectionStale {
		t.Fatalf("published state = %q: a read wrote it", state)
	}
}
