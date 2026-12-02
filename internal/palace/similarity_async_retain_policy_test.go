package palace

// similarity_async_retain_policy_test.go - a retained build failure is outdated
// by a changed build policy VALUE (not by a config revision number), and the
// read path's retainedFailure query shares startOrJoin's predicate and starts
// nothing. Real temporary Stores.

import (
	"context"
	"errors"
	"testing"
	"time"
)

// simrFailedFixture returns a fixture whose first build failed (kernel error
// injected) with a long backoff, and that failure.
func simrFailedFixture(t *testing.T) (*simcFixture, *similarityFailure) {
	t.Helper()
	f := newSimcFixture(t, 4)
	for i := 0; i < 6; i++ {
		f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i)))
	}
	prevMin, prevMax := similarityBackoffMin, similarityBackoffMax
	similarityBackoffMin, similarityBackoffMax = 30*time.Second, 60*time.Second
	similarityBuildHold = func(context.Context) error { return errors.New("injected kernel failure") }
	t.Cleanup(func() {
		_ = f.store.Close()
		similarityBuildHold, similarityBackoffMin, similarityBackoffMax = nil, prevMin, prevMax
	})
	job, held := f.projection.startOrJoin(context.Background(), "main", "not_built")
	if job == nil || held != nil {
		t.Fatalf("first startOrJoin = %v, %v, want a started job", job, held)
	}
	simcJobDone(t, job)
	failure := simcFailureOf(f.projection)
	if failure == nil || failure.policy == nil || *failure.policy != f.policy {
		t.Fatalf("retained failure = %+v, want one recording the build policy %+v", failure, f.policy)
	}
	return f, failure
}

func TestSimilarityRetainTopKChangeAllowsOneFreshAttempt(t *testing.T) {
	ctx := context.Background()
	f, failed := simrFailedFixture(t)
	if again, held := f.projection.startOrJoin(ctx, "main", "not_built"); again != nil || held != failed {
		t.Fatalf("startOrJoin inside the backoff = %v, %v, want the retained failure", again, held)
	}
	f.policy.TopK = 3 // a real build-policy change; the revision stays
	fresh, held := f.projection.startOrJoin(ctx, "main", "not_built")
	if fresh == nil || held != nil || fresh.operationID == failed.operationID {
		t.Fatalf("startOrJoin after a TopK change = %v, %v, want a fresh build despite the backoff", fresh, held)
	}
	simcJobDone(t, fresh)
	got := simcFailureOf(f.projection)
	if got == nil || got.attempt != 1 || got.policy == nil || got.policy.TopK != 3 {
		t.Fatalf("failure after the fresh attempt = %+v, want attempt 1 under TopK 3", got)
	}
	// One fresh attempt only: the new failure holds again.
	if again, held := f.projection.startOrJoin(ctx, "main", "not_built"); again != nil || held != got {
		t.Fatalf("startOrJoin after the fresh failure = %v, %v, want the new retained failure", again, held)
	}
}

func TestSimilarityRetainRevisionBumpWithSameValuesKeepsBackoff(t *testing.T) {
	ctx := context.Background()
	f, failed := simrFailedFixture(t)
	f.revision++ // an ordinary config revision bump; the policy values are identical
	if again, held := f.projection.startOrJoin(ctx, "main", "not_built"); again != nil || held != failed {
		t.Fatalf("startOrJoin after a revision bump = %v, %v, want the backoff kept", again, held)
	}
	if got := f.projection.retainedFailure(ctx, "main"); got != failed {
		t.Fatalf("retainedFailure after a revision bump = %v, want the failure", got)
	}
}

func TestSimilarityRetainUnreadablePolicyCountsAsUnchanged(t *testing.T) {
	ctx := context.Background()
	f, failed := simrFailedFixture(t)
	f.projection.policy = func(context.Context) (SimilarityPolicy, uint64, error) {
		return SimilarityPolicy{}, 0, errors.New("config unreadable")
	}
	if got := f.projection.retainedFailure(ctx, "main"); got != failed {
		t.Fatalf("retainedFailure with an unreadable policy = %v, want the failure (unchanged)", got)
	}
}

func TestSimilarityRetainedFailureQuery(t *testing.T) {
	ctx := context.Background()
	f, failed := simrFailedFixture(t)
	p := f.projection
	if got := p.retainedFailure(ctx, "other"); got != nil {
		t.Fatalf("retainedFailure for a database with no failure = %v, want nil", got)
	}
	if got := p.retainedFailure(ctx, "main"); got != failed {
		t.Fatalf("retainedFailure inside the backoff = %v, want the failure", got)
	}
	// Outdated by policy.
	f.policy.Threshold = 0.9
	if got := p.retainedFailure(ctx, "main"); got != nil {
		t.Fatalf("retainedFailure after a policy change = %v, want nil", got)
	}
	f.policy.Threshold = 0.65
	// Outdated by generation.
	f.add(t, "late", simcPlane(4, 0, 2, 0.9))
	if got := p.retainedFailure(ctx, "main"); got != nil {
		t.Fatalf("retainedFailure after a write = %v, want nil", got)
	}
	// Outdated by cohort.
	cohortFixture, cohortFailed := simrFailedFixture(t)
	cohortFixture.projection.cohort = similarityTestCohortReader(8)
	if got := cohortFixture.projection.retainedFailure(ctx, "main"); got != nil {
		t.Fatalf("retainedFailure after a cohort change = %v (was %v), want nil", got, cohortFailed)
	}
	// Retry due: backdate the retained failure.
	dueFixture, dueFailed := simrFailedFixture(t)
	due := *dueFailed
	due.retryAt = time.Now().Add(-time.Second)
	dueFixture.projection.mu.Lock()
	dueFixture.projection.failed["main"] = &due
	dueFixture.projection.mu.Unlock()
	if got := dueFixture.projection.retainedFailure(ctx, "main"); got != nil {
		t.Fatalf("retainedFailure with the retry due = %v, want nil", got)
	}
}

func TestSimilarityRetainedFailureQueryStartsNothing(t *testing.T) {
	ctx := context.Background()
	f, _ := simrFailedFixture(t)
	p := f.projection
	simcWaitErrors(t, f, 1)
	started, errorsLogged := f.logs.count(`"outcome":"started"`), f.logs.count(`"level":"ERROR"`)
	f.policy.TopK = 3 // outdated: startOrJoin would launch; the query must not
	for i := 0; i < 50; i++ {
		if got := p.retainedFailure(ctx, "main"); got != nil {
			t.Fatalf("retainedFailure = %v, want nil", got)
		}
	}
	if p.jobFor("main") != nil {
		t.Fatal("retainedFailure started a build")
	}
	time.Sleep(50 * time.Millisecond)
	if p.jobFor("main") != nil || f.logs.count(`"outcome":"started"`) != started || f.logs.count(`"level":"ERROR"`) != errorsLogged {
		t.Fatal("retainedFailure started a build or logged")
	}
	if simcFailureOf(p) == nil {
		t.Fatal("retainedFailure dropped the retained failure; only a launch may")
	}
}
