package palace

// similarity_service_burst_confirm_test.go - gormlin_bugs:561 remainder: the
// neighbors and stats loops re-selected without limit when a write landed
// between a selection and its confirmation, and each re-select started a fresh
// catch-up budget. The read now spends one budget across selectForRead and its
// own retries and answers the state it read, stale, with the stale_generation
// marker. Deterministic: the policy reader lands a write when confirmSelection
// calls it; with catchUp it also publishes the caught-up state there, so every
// selection is replaced before it is confirmed (a write hook that keeps up).

import (
	"context"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func simbFromConfirm() bool {
	pc := make([]uintptr, 32)
	frames := runtime.CallersFrames(pc[:runtime.Callers(3, pc)])
	for {
		fr, more := frames.Next()
		if strings.Contains(fr.Function, "confirmSelection") {
			return true
		}
		if !more {
			return false
		}
	}
}

func simbConfirmBurst(t *testing.T, f *simcFixture, n int, catchUp bool) (landed *atomic.Int32) {
	t.Helper()
	landed, armed, inside := &atomic.Int32{}, &atomic.Int32{}, &atomic.Bool{}
	armed.Store(int32(n))
	orig := f.projection.policy
	f.projection.policy = func(ctx context.Context) (SimilarityPolicy, uint64, error) {
		if !inside.Load() && simbFromConfirm() && armed.Add(-1) >= 0 {
			inside.Store(true)
			f.add(t, "confirm"+strconv.Itoa(int(landed.Add(1))), simcPlane(4, 0, 2, 0.5))
			if catchUp {
				if err := f.projection.catchUpNow(ctx, "main"); err != nil {
					t.Errorf("catch-up in the hook: %v", err)
				}
			}
			inside.Store(false)
		}
		return orig(ctx)
	}
	return landed
}

func TestSimilarityReadsDuringConfirmBurstAreBoundedAndStale(t *testing.T) {
	const burst = 60
	for _, tc := range []struct {
		name    string
		catchUp bool
	}{{"stale_at_confirm", false}, {"replaced_before_confirm", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f, first := simbReady(t)
			landed := simbConfirmBurst(t, f, burst, tc.catchUp)
			reply := simsRead(t, f, first, seam.PalaceSimilarityFreshnessCurrent)
			during := landed.Load()
			d := reply.Degradation
			t.Logf("neighbors during a %d-write confirm burst: %d writes landed, state %q, %d records, degradation %+v, stale_bound lines %d",
				burst, during, reply.State, len(reply.Records), d, f.logs.count(`"operation":"stale_bound"`))
			if reply.State != string(ProjectionStale) || d == nil || d.Cause != "stale_generation" || d.Phase != "stale" || d.Answer != "previous_state" || len(reply.Records) == 0 {
				t.Fatalf("neighbors = state %q, %d records, %+v; want the state read, stale, with the stale_generation marker", reply.State, len(reply.Records), d)
			}
			if during >= burst/2 || simsLines(f, `"operation":"stale_bound"`, `"level":"DEBUG"`, `"reader":"neighbors"`) != 1 {
				t.Fatalf("%d of %d writes landed, stale_bound lines %d: the read rode the burst", during, burst, f.logs.count(`"operation":"stale_bound"`))
			}
			before := landed.Load()
			stats, err := f.service.SimilarityStats(context.Background(), seam.PalaceSimilarityStatsRequest{Database: "main", Freshness: seam.PalaceSimilarityFreshnessCurrent})
			t.Logf("stats during the same burst: %d more writes landed, state %q, degradation %+v, err %v", landed.Load()-before, stats.State, stats.Degradation, err)
			if err != nil || stats.State != string(ProjectionStale) || stats.Degradation == nil || stats.Degradation.Phase != "stale" || landed.Load()-before >= burst/4 {
				t.Fatalf("stats = %q, %+v, %v; want bounded and stale", stats.State, stats.Degradation, err)
			}
		})
	}
}
