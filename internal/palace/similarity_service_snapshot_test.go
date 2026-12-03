package palace

// similarity_service_snapshot_test.go - cross-family review of simscale: one
// warm read spun on a failed rebuild (207 retries in 250 ms, one ERROR each),
// and a stamped read wrote the published state a restamp was copying. A read
// against a retained failed build answers at once with the typed cause and logs
// no ERROR; a stamped read writes nothing of the published state. Real temporary Stores.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func simcFailBuilds(t *testing.T, f *simcFixture) {
	t.Helper()
	prevMin, prevMax := similarityBackoffMin, similarityBackoffMax
	similarityBackoffMin, similarityBackoffMax = time.Minute, time.Minute
	similarityBuildHold = func(context.Context) error { return errors.New("injected kernel failure") }
	t.Cleanup(func() {
		_ = f.store.Close()
		similarityBuildHold, similarityBackoffMin, similarityBackoffMax = nil, prevMin, prevMax
	})
}

// simcAssertFailedReads makes 100 current reads and requires each to return at
// once with the typed failure, and the read path to log no ERROR.
func simcAssertFailedReads(t *testing.T, f *simcFixture, id int64, wantAnswer string) {
	t.Helper()
	simcWaitErrors(t, f, 1)
	errorsBefore := f.logs.count(`"level":"ERROR"`)
	if errorsBefore != 1 {
		t.Fatalf("ERROR lines after the failed build = %d, want exactly 1 (the build's own)", errorsBefore)
	}
	failed := simcFailureOf(f.projection)
	if failed == nil {
		t.Fatal("no failure retained")
	}
	// Nothing is building: no previous state is unavailable, a previous one is stale.
	wantState := map[string]string{"none": string(ProjectionUnavailable), "previous_state": string(ProjectionStale)}[wantAnswer]
	var slowest time.Duration
	for i := 0; i < 100; i++ {
		started := time.Now()
		reply, err := f.service.SimilarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{
			Database: "main", MemoryID: id, Limit: 50, Freshness: seam.PalaceSimilarityFreshnessCurrent})
		d, elapsed := reply.Degradation, time.Since(started)
		slowest = max(slowest, elapsed)
		if err != nil || elapsed > 50*time.Millisecond || d == nil || reply.State != wantState ||
			d.Mode != seam.PalaceSimilarityDegradationBuilding || d.Phase != "failed" || d.Cause != "similarity_unavailable" ||
			d.OperationID != failed.operationID || d.Answer != wantAnswer {
			t.Fatalf("read %d after the failure = %s, state %q, %+v (%v), want an immediate typed failure of %s, state %q",
				i, elapsed, reply.State, d, err, failed.operationID, wantState)
		}
	}
	t.Logf("100 current reads after failed build %s: slowest %s, state %q, cause %q, ERROR lines %d, failed_read DEBUG lines %d",
		failed.operationID, slowest, wantState, failed.cause, f.logs.count(`"level":"ERROR"`), f.logs.count(`"operation":"failed_read"`))
	if n := f.logs.count(`"level":"ERROR"`); n != errorsBefore {
		t.Fatalf("ERROR lines after 100 reads = %d, want still %d: the read path must not log ERROR", n, errorsBefore)
	}
	if n := f.logs.count(`"operation":"failed_read"`); n < 100 {
		t.Fatalf("failed_read DEBUG lines = %d, want one per read", n)
	}
	if f.logs.count(`"operation_id":"`+failed.operationID+`"`) < 100 {
		t.Fatal("the read lines do not name the failed build")
	}
}

func TestSimilarityReadAfterFailedBuildAnswersAtOnceWithTheCause(t *testing.T) {
	f := newSimcFixture(t, 4)
	var first int64
	for i := 0; i < 6; i++ {
		id := f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i)))
		if i == 0 {
			first = id
		}
	}
	simcFailBuilds(t, f)
	// The read that waits for the build sees it fail; it is allowed to say so as an error.
	started := time.Now()
	reply, err := f.service.SimilarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{
		Database: "main", MemoryID: first, Limit: 50, Freshness: seam.PalaceSimilarityFreshnessCurrent})
	t.Logf("first read (waits on the build) after %s: state %q, degradation %+v, error: %v", time.Since(started), reply.State, reply.Degradation, err)
	simcAssertFailedReads(t, f, first, "none")
	if n := f.logs.count(`"outcome":"started"`); n != 1 {
		t.Fatalf("builds started = %d, want exactly 1 for 101 reads", n)
	}
}

// The warm path: a state exists, a bulk write needs a full build, the build
// fails. The read answers the earlier state, stale, with the failure cause.
func TestSimilarityWarmReadAfterFailedRebuildDoesNotSpin(t *testing.T) {
	f := newSimcFixture(t, 4)
	var first int64
	for i := 0; i < 6; i++ {
		id := f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i)))
		if i == 0 {
			first = id
		}
	}
	f.neighbors(t, first, 0)
	simcWaitReady(t, f.projection, f.store)
	simcFailBuilds(t, f)
	f.projection.stopWrites() // no background catch-up: the read meets the bulk change itself
	for i := 0; i < similarityIncrementalMaxRows(6)+10; i++ {
		f.add(t, "bulk"+string(rune('a'+i%26))+string(rune('a'+i/26)), simcPlane(4, 0, 2, 0.5))
	}
	started := time.Now()
	reply, err := f.service.SimilarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{
		Database: "main", MemoryID: first, Limit: 50, Freshness: seam.PalaceSimilarityFreshnessCurrent})
	if err != nil || reply.Degradation == nil || reply.Degradation.Phase != "failed" || reply.Degradation.Answer != "previous_state" {
		t.Fatalf("warm read after the failed rebuild = %+v (%v) after %s, want the previous state with the typed failure", reply.Degradation, err, time.Since(started))
	}
	if n := f.logs.count(`"outcome":"started"`); n != 2 { // the first build and the one failed rebuild
		t.Fatalf("builds started = %d, want 2: the warm read must not retry the failed rebuild", n)
	}
	simcAssertFailedReads(t, f, first, "previous_state")
}

// A stamped read writes nothing of the published state while it is republished.
// Meaningful under -race.
func TestSimilarityStampedReadsWhileStateRepublished(t *testing.T) {
	f := newSimcFixture(t, 4)
	var first int64
	for i := 0; i < 6; i++ {
		id := f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i)))
		if i == 0 {
			first = id
		}
	}
	f.neighbors(t, first, 0)
	simcWaitReady(t, f.projection, f.store)
	f.projection.stopWrites() // only this test's restamps republish the state
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for r := 0; r < 8; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, err := f.service.SimilarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{
					Database: "main", MemoryID: first, Limit: 50, Freshness: seam.PalaceSimilarityFreshnessStamped}); err != nil {
					t.Errorf("stamped read: %v", err)
					return
				}
			}
		}()
	}
	for i := 0; i < 60; i++ {
		// A write that changes no vector: the restamp copies the published state.
		similarityTestSaveMemory(t, f.store, "main", "save-restamp"+string(rune('a'+i%26))+string(rune('a'+i/26)), "restamp")
		if err := f.projection.catchUpNow(context.Background(), "main"); err != nil && !similarityIsStale(err) {
			t.Errorf("restamp %d: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()
}
