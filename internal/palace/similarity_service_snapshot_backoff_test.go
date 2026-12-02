package palace

// similarity_service_snapshot_backoff_test.go - cross-family review of simscale,
// s_snap: a warm current read at a failed generation must answer from the
// retained failure BEFORE it catches up (a catch-up is a memory walk and logs a
// full_build_needed receipt each time), and a stamped A -> B -> A policy cycle
// is pinned as ready -> empty -> stale (ruling 4). Real temporary Stores.

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// simsLines counts log lines holding every one of the substrings.
func simsLines(f *simcFixture, substrs ...string) int {
	f.logs.mu.Lock()
	defer f.logs.mu.Unlock()
	n := 0
lines:
	for _, line := range strings.Split(f.logs.buf.String(), "\n") {
		for _, s := range substrs {
			if !strings.Contains(line, s) {
				continue lines
			}
		}
		n++
	}
	return n
}

// simsWalks is every receipt a catch-up walk leaves: the INFO fallback receipt
// of the delta and the DEBUG settle line of the attempt, both full_build_needed.
func simsWalks(f *simcFixture) (info, all int) {
	return simsLines(f, `"level":"INFO"`, `"outcome":"full_build_needed"`), simsLines(f, `"outcome":"full_build_needed"`)
}

func simsRead(t *testing.T, f *simcFixture, id int64, freshness seam.PalaceSimilarityFreshness) seam.PalaceSimilarityNeighborsReply {
	t.Helper()
	reply, err := f.service.SimilarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{
		Database: "main", MemoryID: id, Limit: 50, Freshness: freshness})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return reply
}

// simsWarmFailed builds a state, drops the background hook, fails every build
// and makes a bulk change (more rows than a catch-up may take), so the next
// current read meets a stale state that needs a full build.
func simsWarmFailed(t *testing.T) (*simcFixture, int64) {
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
	simcFailBuilds(t, f)
	f.projection.stopWrites()
	for i := 0; i < similarityIncrementalMaxRows(6)+10; i++ {
		f.add(t, "bulk"+string(rune('a'+i%26))+string(rune('a'+i/26)), simcPlane(4, 0, 2, 0.5))
	}
	return f, first
}

// simsHeld requires reads to be the typed failure of failed, at once.
func simsHeld(t *testing.T, f *simcFixture, id int64, failed *similarityFailure, reads int, wantAnswer, wantState string) {
	t.Helper()
	for i := 0; i < reads; i++ {
		reply := simsRead(t, f, id, seam.PalaceSimilarityFreshnessCurrent)
		d := reply.Degradation
		if d == nil || d.Phase != similarityPhaseFailed || d.Cause != failed.cause || d.OperationID != failed.operationID ||
			d.Answer != wantAnswer || reply.State != wantState {
			t.Fatalf("read %d = state %q, %+v, want the failure %s (cause %q), answer %q, state %q",
				i, reply.State, d, failed.operationID, failed.cause, wantAnswer, wantState)
		}
	}
}

func TestSimilarityWarmReadsInsideBackoffDoNotWalkOrLog(t *testing.T) {
	f, first := simsWarmFailed(t)
	simsRead(t, f, first, seam.PalaceSimilarityFreshnessCurrent) // meets the bulk change, the build fails
	simcWaitErrors(t, f, 1)
	failed := simcFailureOf(f.projection)
	if failed == nil {
		t.Fatal("no failure retained after the failed warm rebuild")
	}
	info, all := simsWalks(f)
	started, errs := f.logs.count(`"outcome":"started"`), f.logs.count(`"level":"ERROR"`)
	simsHeld(t, f, first, failed, 8, "previous_state", string(ProjectionStale))
	infoAfter, allAfter := simsWalks(f)
	t.Logf("8 warm current reads inside the backoff: full_build_needed INFO %d -> %d, all levels %d -> %d, started %d, ERROR %d",
		info, infoAfter, all, allAfter, f.logs.count(`"outcome":"started"`), f.logs.count(`"level":"ERROR"`))
	if infoAfter != info || allAfter != all {
		t.Fatalf("full_build_needed lines grew by %d INFO / %d total across 8 reads inside the backoff: each read walked the memories", infoAfter-info, allAfter-all)
	}
	if f.logs.count(`"outcome":"started"`) != started || f.logs.count(`"level":"ERROR"`) != errs {
		t.Fatal("a read inside the backoff started a build or logged an ERROR")
	}
}

// The graph read's derived similar edges (derivedAt) take the same guard: before
// the join each of 8 graph reads inside the backoff walked once (+8 INFO).
func TestSimilarityGraphDerivedReadsInsideBackoffDoNotWalk(t *testing.T) {
	f, first := simsWarmFailed(t)
	simsRead(t, f, first, seam.PalaceSimilarityFreshnessCurrent)
	simcWaitErrors(t, f, 1)
	failed := simcFailureOf(f.projection)
	info, all := simsWalks(f)
	view, err := f.store.AcquireView(context.Background(), "main")
	if err != nil || failed == nil {
		t.Fatalf("view %v, failure %v", err, failed)
	}
	defer view.Release()
	for i := 0; i < 8; i++ {
		if d := f.projection.derivedAt(context.Background(), view); d.state != failed.cause || d.build == nil || d.build.Phase != similarityPhaseFailed {
			t.Fatalf("graph read %d = state %q, %+v; want the retained failure %s", i, d.state, d.build, failed.operationID)
		}
	}
	if infoAfter, allAfter := simsWalks(f); infoAfter != info || allAfter != all {
		t.Fatalf("full_build_needed lines grew by %d INFO / %d total across 8 graph reads inside the backoff", infoAfter-info, allAfter-all)
	}
}

func TestSimilarityWriteAfterFailureEndsTheBackoffForTheNextRead(t *testing.T) {
	f, first := simsWarmFailed(t)
	simsRead(t, f, first, seam.PalaceSimilarityFreshnessCurrent)
	simcWaitErrors(t, f, 1)
	failed := simcFailureOf(f.projection)
	simsHeld(t, f, first, failed, 2, "previous_state", string(ProjectionStale))
	started := f.logs.count(`"outcome":"started"`)
	f.add(t, "late", simcPlane(4, 0, 3, 0.7)) // a write: the retained failure is for another generation
	reply := simsRead(t, f, first, seam.PalaceSimilarityFreshnessCurrent)
	if f.logs.count(`"outcome":"started"`) != started+1 {
		t.Fatalf("builds started after the write = %d, want %d: the next read must start a fresh attempt", f.logs.count(`"outcome":"started"`), started+1)
	}
	fresh := simcFailureOf(f.projection)
	if fresh == nil || fresh == failed || fresh.operationID == failed.operationID || fresh.attempt != 1 {
		t.Fatalf("failure after the write = %+v, want a new attempt 1 failure (was %s)", fresh, failed.operationID)
	}
	if d := reply.Degradation; d == nil || d.Phase != similarityPhaseFailed || d.OperationID != fresh.operationID {
		t.Fatalf("read after the write = %+v, want the fresh failure %s", d, fresh.operationID)
	}
	simsHeld(t, f, first, fresh, 2, "previous_state", string(ProjectionStale)) // and holds again
}

// A state built under a policy other than the configured one, with a retained
// failure for the configured one inside its backoff (the write hook starts a
// build without retiring the state): a current read must not walk to re-derive.
func TestSimilarityPolicyChangedReadsInsideBackoffDoNotWalk(t *testing.T) {
	f, first := simsWarmFailed(t)
	f.policy.TopK, f.revision = 3, f.revision+1 // narrower than the built state
	if job := f.projection.startJob("main", "bulk_change"); job == nil {
		t.Fatal("no build started under the new policy")
	} else {
		simcJobDone(t, job)
	}
	simcWaitErrors(t, f, 1)
	failed := simcFailureOf(f.projection)
	if failed == nil || failed.policy == nil || failed.policy.TopK != 3 {
		t.Fatalf("retained failure = %+v, want one for TopK 3", failed)
	}
	info, all := simsWalks(f)
	simsHeld(t, f, first, failed, 8, "none", string(ProjectionUnavailable))
	infoAfter, allAfter := simsWalks(f)
	t.Logf("8 current reads at a changed policy inside the backoff: full_build_needed INFO %d -> %d, all levels %d -> %d", info, infoAfter, all, allAfter)
	if infoAfter != info || allAfter != all {
		t.Fatalf("full_build_needed lines grew by %d INFO / %d total: the policy-changed branch walked inside the backoff", infoAfter-info, allAfter-all)
	}
	if _, ok := f.projection.selectBuilt("main"); !ok {
		t.Fatal("the kept state was retired by a read inside the backoff; only a catch-up or a build may")
	}
}

// RULING 4, pinned: policy VALUES and cohort decide what a stamped read serves; a
// config revision bump alone does not. A -> B -> A: ready, empty, stale. The state
// was computed under the values configured now, so it is answered as stale (older
// generation or config revision), and under B it is never served.
func TestStampedPolicyCycleIsReadyThenEmptyThenStale(t *testing.T) {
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
	stamped := seam.PalaceSimilarityFreshnessStamped
	a := simsRead(t, f, first, stamped)
	if a.State != string(ProjectionReady) || len(a.Records) == 0 {
		t.Fatalf("stamped at A = %q with %d records, want ready with records", a.State, len(a.Records))
	}
	builtRevision := a.ConfigRevision
	policyA := f.policy
	f.policy.Threshold, f.revision = 0.95, f.revision+1 // B
	for i := 0; i < 3; i++ {                            // under B a stamped read never serves A's records, and repairs nothing
		if b := simsRead(t, f, first, stamped); b.State != string(ProjectionEmpty) || len(b.Records) != 0 || b.Returned != 0 {
			t.Fatalf("stamped read %d at B = %q with %d records, want empty with none", i, b.State, len(b.Records))
		}
	}
	f.policy, f.revision = policyA, f.revision+1 // back to A's values, a newer revision
	back := simsRead(t, f, first, stamped)
	if back.State != string(ProjectionStale) || back.ConfigRevision != builtRevision {
		t.Fatalf("stamped at A again = %q at revision %d, want stale at the built revision %d", back.State, back.ConfigRevision, builtRevision)
	}
	if !reflect.DeepEqual(back.Records, a.Records) {
		t.Fatalf("stamped at A again = %+v, want the same records as before: %+v", back.Records, a.Records)
	}
	time.Sleep(10 * time.Millisecond)
	if again := simsRead(t, f, first, stamped); again.State != string(ProjectionStale) {
		t.Fatalf("a stamped read repaired the state: %q, want stale", again.State)
	}
}
