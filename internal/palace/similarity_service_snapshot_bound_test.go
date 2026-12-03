package palace

// similarity_service_snapshot_bound_test.go - gormlin_bugs:561, review of the
// similarity join: a successful build sent selectForRead around again without
// spending from the read's one catch-up budget, so a current read followed
// every policy change (or every discarded state) through a full build each.
// Both probes are deterministic: the policy reader, which every selection and
// every build calls, is the hook. As in the review each probe acts eight times
// and then settles, so a read without the bound ends (ready) instead of hanging.

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const simbChanges = 8

// simbHook wraps the policy reader so that act runs on every policy read (a
// build's own included) and returns how many states were published so far.
func simbHook(f *simcFixture, act func(published int32, base SimilarityPolicy) SimilarityPolicy) *atomic.Int32 {
	published, lastID := &atomic.Int32{}, uint64(0)
	orig := f.projection.policy
	f.projection.policy = func(ctx context.Context) (SimilarityPolicy, uint64, error) {
		p, rev, err := orig(ctx)
		if sel, ok := f.projection.selectBuilt("main"); ok && sel.identity != lastID {
			lastID = sel.identity
			published.Add(1)
		}
		return act(published.Load(), p), rev, err
	}
	return published
}

func simbWant(t *testing.T, f *simcFixture, reply seam.PalaceSimilarityNeighborsReply, published int32) {
	t.Helper()
	d := reply.Degradation
	t.Logf("state %q, records %d, degradation %+v, publications %d, stale_bound lines %d",
		reply.State, len(reply.Records), d, published, f.logs.count(`"operation":"stale_bound"`))
	if reply.State != string(ProjectionStale) || d == nil || d.Cause != "stale_generation" || d.Phase != "stale" || d.Answer != "none" ||
		d.Mode != seam.PalaceSimilarityDegradationBuilding {
		t.Fatalf("read = state %q, %+v; want stale with the stale_generation marker, answer none", reply.State, d)
	}
	if len(reply.Records) != 0 {
		t.Fatalf("read carries %d records; no compatible state could answer, so none", len(reply.Records))
	}
	if published > similarityStaleRounds+1 { // the one the read started with, then at most the budget
		t.Fatalf("%d states were published during one read; the budget is %d rounds", published, similarityStaleRounds)
	}
	if n := f.logs.count(`"operation":"stale_bound"`); n != 1 ||
		simsLines(f, `"operation":"stale_bound"`, `"level":"DEBUG"`, `"answer":"none"`, `"cause":"stale_generation"`) != 1 {
		t.Fatalf("stale_bound DEBUG lines = %d, want exactly one, answer none", n)
	}
}

// The reviewer's first probe: TopK changes after each publication.
func TestSimilarityCurrentReadFollowingPolicyChangesIsBoundedStaleWithNoRecords(t *testing.T) {
	f, first := simbReady(t)
	published := simbHook(f, func(n int32, p SimilarityPolicy) SimilarityPolicy { p.TopK += int(min(n, simbChanges)); return p })
	reply := simsRead(t, f, first, seam.PalaceSimilarityFreshnessCurrent)
	simbWant(t, f, reply, published.Load())
}

// The reviewer's second probe: the state is discarded before each reselection
// (not while a build runs: that would be the build's own read).
func TestSimilarityCurrentReadWithStateDiscardedEachRoundIsBoundedStaleWithNoRecords(t *testing.T) {
	f, first := simbReady(t)
	discards := &atomic.Int32{}
	published := simbHook(f, func(_ int32, p SimilarityPolicy) SimilarityPolicy {
		if sel, ok := f.projection.selectBuilt("main"); ok && f.projection.jobFor("main") == nil && discards.Add(1) <= simbChanges {
			f.projection.invalidateSelected("main", sel.identity)
		}
		return p
	})
	reply := simsRead(t, f, first, seam.PalaceSimilarityFreshnessCurrent)
	simbWant(t, f, reply, published.Load())
}

// A read whose policy settles is not bounded: one change is one build, and ready.
func TestSimilarityCurrentReadAfterOnePolicyChangeIsReadyAndLogsNoBound(t *testing.T) {
	f, first := simbReady(t)
	simbHook(f, func(n int32, p SimilarityPolicy) SimilarityPolicy {
		if n >= 1 {
			p.TopK += 5
		}
		return p
	})
	reply := simsRead(t, f, first, seam.PalaceSimilarityFreshnessCurrent)
	if reply.State != string(ProjectionReady) || reply.Degradation != nil || len(reply.Records) == 0 || f.logs.count(`"operation":"stale_bound"`) != 0 {
		t.Fatalf("read after one policy change = %q, %+v, %d records, bound lines %d; want ready, no marker, records, no bound line",
			reply.State, reply.Degradation, len(reply.Records), f.logs.count(`"operation":"stale_bound"`))
	}
}
