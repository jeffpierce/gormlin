package palace

// similarity_async_retain_test.go - the producer side of the cross-family
// review of simscale: a failed background build is retained with its cause,
// backs off before it restarts (unless the generation changed), logs ONE
// ERROR, and the start-or-join entry point never runs two builds for one
// database. Real temporary Stores.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func simcJobDone(t *testing.T, job *similarityJob) {
	t.Helper()
	select {
	case <-job.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the build never finished")
	}
}

// simcWaitErrors waits for n ERROR lines: runJob logs just after it closes done.
func simcWaitErrors(t *testing.T, f *simcFixture, n int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); f.logs.count(`"level":"ERROR"`) < n && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
}

func simcFailureOf(p *SimilarityProjection) *similarityFailure {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failed["main"]
}

// simcExpireBackoff makes the retained failure's backoff run out now, by storing
// a copy whose retryAt has passed (a failure is immutable once stored; a later
// one replaces the pointer). The test then waits on no clock: the backoff is
// long enough never to lapse by itself, and this is its end.
func simcExpireBackoff(t *testing.T, p *SimilarityProjection) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	f := p.failed["main"]
	if f == nil {
		t.Fatal("no retained failure to expire")
	}
	expired := *f
	expired.retryAt = time.Now().Add(-time.Second)
	p.failed["main"] = &expired
}

func TestSimilarityAsyncFailedBuildIsRetainedBacksOffAndLogsOnce(t *testing.T) {
	ctx := context.Background()
	f := newSimcFixture(t, 4)
	for i := 0; i < 6; i++ {
		f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i)))
	}
	prevMin, prevMax := similarityBackoffMin, similarityBackoffMax
	// Far longer than any test run, so "inside the backoff" never lapses on a
	// loaded machine; simcExpireBackoff ends it explicitly.
	backoffMin := time.Hour
	similarityBackoffMin, similarityBackoffMax = backoffMin, 4*time.Hour
	injected := errors.New("injected kernel failure")
	similarityBuildHold = func(context.Context) error { return injected }
	t.Cleanup(func() {
		_ = f.store.Close()
		similarityBuildHold, similarityBackoffMin, similarityBackoffMax = nil, prevMin, prevMax
	})
	if status := f.projection.buildStatus("main"); status.Running || status.Failed {
		t.Fatalf("status before any build = %+v, want none", status)
	}

	job, failure := f.projection.startOrJoin(ctx, "main", "not_built")
	if job == nil || failure != nil {
		t.Fatalf("first startOrJoin = %v, %v, want a started job", job, failure)
	}
	simcJobDone(t, job)
	status := f.projection.buildStatus("main")
	if !status.Failed || status.Running || status.Cause != "similarity_unavailable" || !errors.Is(status.Err, injected) ||
		status.RetryAfter <= 0 || status.RetryAfter > backoffMin || status.OperationID != job.operationID {
		t.Fatalf("status after the failure = %+v, want failed with the injected error and a retry_after", status)
	}

	// Reads in a burst: nothing restarts, nothing logs again.
	for i := 0; i < 200; i++ {
		again, held := f.projection.startOrJoin(ctx, "main", "not_built")
		if again != nil || held == nil || !errors.Is(held.err, injected) || held.refusal() == nil {
			t.Fatalf("startOrJoin %d inside the backoff = %v, %v, want the retained failure", i, again, held)
		}
	}
	simcWaitErrors(t, f, 1)
	if f.logs.count(`"outcome":"started"`) != 1 || f.logs.count(`"level":"ERROR"`) != 1 ||
		f.logs.count(`"error_cause":"similarity_unavailable"`) != 1 || f.logs.count("injected kernel failure") != 1 {
		t.Fatal("want one build started and ONE ERROR carrying the real error, however many reads came")
	}

	// After the backoff it restarts; the next backoff doubles.
	simcExpireBackoff(t, f.projection)
	second, _ := f.projection.startOrJoin(ctx, "main", "not_built")
	if second == nil || second.operationID == job.operationID {
		t.Fatalf("startOrJoin after the backoff = %v, want a new build", second)
	}
	simcJobDone(t, second)
	if got := simcFailureOf(f.projection); got == nil || got.attempt != 2 || got.retryAt.Sub(got.at) != 2*backoffMin {
		t.Fatalf("second failure = %+v, want attempt 2 and a doubled backoff", got)
	}

	// A changed generation restarts at once, inside the backoff, and starts the count over.
	f.add(t, "late", simcPlane(4, 0, 2, 0.9))
	third, held := f.projection.startOrJoin(ctx, "main", "not_built")
	if third == nil || held != nil || third.operationID == second.operationID {
		t.Fatalf("startOrJoin after a write = %v, %v, want a new build despite the backoff", third, held)
	}
	simcJobDone(t, third)
	if got := simcFailureOf(f.projection); got == nil || got.attempt != 1 {
		t.Fatalf("failure after the generation change = %+v, want attempt 1", got)
	}
	simcWaitErrors(t, f, 3)
	if f.logs.count(`"outcome":"started"`) != 3 || f.logs.count(`"level":"ERROR"`) != 3 {
		t.Fatal("want three builds started and exactly one ERROR each")
	}

	// A build that succeeds clears the retained failure.
	similarityBuildHold = nil
	simcExpireBackoff(t, f.projection)
	ok, _ := f.projection.startOrJoin(ctx, "main", "not_built")
	if ok == nil {
		t.Fatal("no build started after the backoff")
	}
	simcJobDone(t, ok)
	if status := f.projection.buildStatus("main"); status.Failed || status.Running || simcFailureOf(f.projection) != nil {
		t.Fatalf("status after a good build = %+v, want none", status)
	}
}

func TestSimilarityAsyncStartOrJoinRunsOneBuild(t *testing.T) {
	f := newSimcFixture(t, 4)
	for i := 0; i < 6; i++ {
		f.add(t, "m"+string(rune('a'+i)), simcPlane(4, 0, 1, 0.99-0.01*float64(i)))
	}
	release := simcHoldBuilds(t, f.store)
	const callers = 32
	var wg sync.WaitGroup
	jobs := make([]*similarityJob, callers)
	start := make(chan struct{})
	for i := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			jobs[i], _ = f.projection.startOrJoin(context.Background(), "main", "not_built")
		}()
	}
	close(start)
	wg.Wait()
	for i, job := range jobs {
		if job == nil || job != jobs[0] {
			t.Fatalf("caller %d got job %p, want the one shared job %p", i, job, jobs[0])
		}
	}
	if status := f.projection.buildStatus("main"); !status.Running || status.OperationID != jobs[0].operationID {
		t.Fatalf("status during the build = %+v, want running %s", status, jobs[0].operationID)
	}
	// An explicit rebuild waits on the running job; it does not start its own.
	if joined, _ := f.projection.startOrJoin(context.Background(), "main", "explicit"); joined != jobs[0] {
		t.Fatal("a late startOrJoin did not join the running build")
	}
	release()
	simcJobDone(t, jobs[0])
	if n := f.logs.count(`"outcome":"started"`); n != 1 {
		t.Fatalf("builds started = %d, want exactly 1", n)
	}
}
