package palace

// similarity_service_snapshot_burst_test.go - gormlin_bugs:561: a current read
// during a write burst looped on stale catch-ups for the whole burst (15-32 s
// for 60 writes). The read now bounds its catch-up rounds and answers the last
// published state, stale, with a visible marker. The burst is deterministic: the
// policy reader, which every catch-up attempt calls between taking its View and
// publishing, lands one write per call, so every attempt is superseded.

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// simbBurst makes the next n policy reads each land one write.
func simbBurst(t *testing.T, f *simcFixture, n int) (landed *atomic.Int32) {
	t.Helper()
	landed, armed := &atomic.Int32{}, &atomic.Int32{}
	armed.Store(int32(n))
	orig := f.projection.policy
	f.projection.policy = func(ctx context.Context) (SimilarityPolicy, uint64, error) {
		if armed.Add(-1) >= 0 {
			f.add(t, "burst"+strconv.Itoa(int(landed.Add(1))), simcPlane(4, 0, 2, 0.5))
		}
		return orig(ctx)
	}
	return landed
}

func simbReady(t *testing.T) (*simcFixture, int64) {
	t.Helper()
	f := newSimcFixture(t, 4)
	var first int64
	for i := 0; i < 6; i++ {
		if id := f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i))); i == 0 {
			first = id
		}
	}
	f.neighbors(t, first, 0)
	simcWaitReady(t, f.projection, f.store)
	f.projection.stopWrites()
	return f, first
}

func TestSimilarityCurrentReadDuringWriteBurstIsBoundedAndStale(t *testing.T) {
	f, first := simbReady(t)
	const burst = 60
	landed := simbBurst(t, f, burst)
	started := time.Now()
	reply := simsRead(t, f, first, seam.PalaceSimilarityFreshnessCurrent)
	elapsed, during := time.Since(started), landed.Load()
	t.Logf("current read during a %d-write burst: %s, %d writes landed during it, state %q, degradation %+v, stale_bound lines %d",
		burst, elapsed, during, reply.State, reply.Degradation, f.logs.count(`"operation":"stale_bound"`))
	d := reply.Degradation
	if reply.State != string(ProjectionStale) || d == nil || d.Cause != "stale_generation" || d.Phase != "stale" ||
		d.Answer != "previous_state" || d.Mode != seam.PalaceSimilarityDegradationBuilding {
		t.Fatalf("read during the burst = state %q, %+v; want stale with the stale_generation marker (answer previous_state)", reply.State, d)
	}
	if len(reply.Records) == 0 {
		t.Fatal("the stale answer carries no records; it must be the last published state")
	}
	if during >= burst/2 {
		t.Fatalf("%d of %d burst writes landed while the read ran: it rode the burst instead of stopping at its bound", during, burst)
	}
	if n := f.logs.count(`"operation":"stale_bound"`); n != 1 || f.logs.count(`"level":"DEBUG"`) == 0 ||
		simsLines(f, `"operation":"stale_bound"`, `"level":"DEBUG"`, `"attempts":3`, `"generations_seen"`) != 1 {
		t.Fatalf("stale_bound DEBUG lines = %d, want exactly one at DEBUG naming attempts 3 and the generations seen", n)
	}
	// The burst over, the same read is ready again (and a read with no writes never needed the bound).
	f.projection.policy = func(context.Context) (SimilarityPolicy, uint64, error) { return f.policy, f.revision, nil }
	if again := simsRead(t, f, first, seam.PalaceSimilarityFreshnessCurrent); again.State != string(ProjectionReady) || again.Degradation != nil {
		t.Fatalf("current read after the burst = %q, %+v, want ready", again.State, again.Degradation)
	}
}

func TestSimilarityCurrentReadWithoutWritesIsReadyAndLogsNoBound(t *testing.T) {
	f, first := simbReady(t)
	f.add(t, "one", simcPlane(4, 0, 2, 0.5)) // stale, one catch-up closes it
	reply := simsRead(t, f, first, seam.PalaceSimilarityFreshnessCurrent)
	if reply.State != string(ProjectionReady) || reply.Degradation != nil || f.logs.count(`"operation":"stale_bound"`) != 0 {
		t.Fatalf("current read with no writes in flight = %q, %+v, bound lines %d; want ready, no marker, no bound line",
			reply.State, reply.Degradation, f.logs.count(`"operation":"stale_bound"`))
	}
}
