package palace

// similarity_async_retain.go - Gormlin-native. The producer side of the
// background build's failure handling (cross-family review of simscale: one
// warm read retried a failed build 207 times in 250 ms, one ERROR each, and an
// explicit rebuild could run beside the job).
//
// A failed build is RETAINED per database (p.failed, under p.mu) with its typed
// cause, its real error, the time, and the generation and cohort it was for.
// The job does not start again for that database before a backoff (5 s,
// doubling to 60 s) unless the generation or the cohort changed. runJob logs
// the failed build once, at ERROR, with the real error; the read path logs
// nothing per read, it asks buildStatus or startOrJoin.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// similarityPhaseFailed is the degradation phase of a read answered from a
// retained failure (failedRead): the last build failed, its retry is not due.
const similarityPhaseFailed = "failed"

// similarityUnbuiltState is the reply state of a read with no state to answer
// from. A retained failure is unavailable, not rebuilding: nothing runs until
// its retry. A read stopped at its stale bound with nothing to answer is stale
// (nothing runs either). A running build is rebuilding for a current read; else empty.
func similarityUnbuiltState(d *seam.PalaceSimilarityDegradation, freshness seam.PalaceSimilarityFreshness) string {
	switch {
	case d != nil && d.Phase == similarityPhaseFailed:
		return string(ProjectionUnavailable)
	case d != nil && d.Phase == similarityPhaseStale:
		return string(ProjectionStale)
	case d != nil && freshness == seam.PalaceSimilarityFreshnessCurrent:
		return string(ProjectionRebuilding)
	}
	return string(ProjectionEmpty)
}

// The backoff between a failed build and its restart. Vars so a test can
// shorten them.
var (
	similarityBackoffMin = 5 * time.Second
	similarityBackoffMax = 60 * time.Second
)

// similarityFailure is the last failed build of a database. Immutable once
// stored: a later failure replaces the pointer.
type similarityFailure struct {
	database, operationID string
	cause                 string // typed: similarityErrorCause(err)
	rebuildCause          string // why the build was started
	err                   error  // the build's own error
	at, retryAt           time.Time
	attempt               int // consecutive failures at this generation and cohort
	generation            Generation
	cohort                VectorCohort
	policy                *SimilarityPolicy // the policy the build resolved; nil: never read, counts as unchanged
}

func similarityBackoff(attempt int) time.Duration {
	d := similarityBackoffMin
	for i := 1; i < attempt && d < similarityBackoffMax; i++ {
		d *= 2
	}
	return min(d, similarityBackoffMax)
}

// refusal is the typed error a read returns while the failure is retained.
func (f *similarityFailure) refusal() error {
	return projectionUnavailable(fmt.Sprintf("The Palace similarity build %s failed (%s): %v; it is retried after %s",
		f.operationID, f.cause, f.err, f.retryAt.Format(time.RFC3339)), CauseProjectionUnavailable)
}

// similarityBuildStatus is buildStatus's answer: exactly one of Running,
// Failed, or neither (no build is running and none failed).
type similarityBuildStatus struct {
	Running     bool
	OperationID string  // Running or Failed: the build's operation id
	Percent     float64 // Running
	Failed      bool
	Cause       string        // Failed: typed cause
	Err         error         // Failed: the build's real error
	RetryAfter  time.Duration // Failed: wait left before a restart (0: due now)
	FailedAt    time.Time     // Failed
}

// buildStatus is the ONE read-only query for the read path: build running
// (OperationID, Percent) | last build failed (Cause, Err, RetryAfter) | none.
// It starts nothing and logs nothing. A running build wins over an older
// retained failure.
func (p *SimilarityProjection) buildStatus(database string) similarityBuildStatus {
	p.mu.Lock()
	job, f := p.jobs[database], p.failed[database]
	p.mu.Unlock()
	switch {
	case job != nil:
		return similarityBuildStatus{Running: true, OperationID: job.operationID, Percent: job.degradation("").Percent}
	case f != nil:
		return similarityBuildStatus{Failed: true, OperationID: f.operationID, Cause: f.cause, Err: f.err,
			RetryAfter: max(time.Until(f.retryAt), 0), FailedAt: f.at}
	}
	return similarityBuildStatus{}
}

// startOrJoin is the ONE entry point that starts database's background build or
// joins the running one; an explicit rebuild waits on the returned job (job.wait,
// job.done, job.err) and so never runs beside it. Results:
//
//	(job, nil)     the running job, or one just started
//	(nil, failure) a failed build is retained and its backoff has not run out,
//	               nothing was started; failure.refusal() is the typed error
//	(nil, nil)     the projection is closed
//
// A retained failure no longer holds when the generation, the cohort or the
// build policy VALUES it was for have changed (see heldFailure).
func (p *SimilarityProjection) startOrJoin(ctx context.Context, database, cause string) (*similarityJob, *similarityFailure) {
	seen, running, outdated := p.assessFailure(ctx, database)
	if f := heldFailure(seen, running, outdated, time.Now()); f != nil {
		return nil, f
	}
	return p.launchJob(database, cause, seen, seen != nil && !running && outdated)
}

// retainedFailure is the read path's query: the failure startOrJoin would
// honour for database right now (retained, no build running, inside its
// backoff, not outdated by generation, cohort or policy), or nil. It starts
// nothing and logs nothing; pass the result to failedRead.
func (p *SimilarityProjection) retainedFailure(ctx context.Context, database string) *similarityFailure {
	seen, running, outdated := p.assessFailure(ctx, database)
	return heldFailure(seen, running, outdated, time.Now())
}

// assessFailure reads database's retained failure, whether a build runs, and
// whether the failure is outdated.
func (p *SimilarityProjection) assessFailure(ctx context.Context, database string) (f *similarityFailure, running, outdated bool) {
	p.mu.Lock()
	f = p.failed[database]
	running = p.jobs[database] != nil
	p.mu.Unlock()
	return f, running, f != nil && !running && p.failureOutdated(ctx, database, f)
}

// heldFailure is the ONE predicate: f when a start would be refused by it.
func heldFailure(f *similarityFailure, running, outdated bool, now time.Time) *similarityFailure {
	if f == nil || running || outdated || !now.Before(f.retryAt) {
		return nil
	}
	return f
}

// startJob is startOrJoin for callers that only need the job: nil means closed
// or in backoff (startOrJoin tells them apart).
func (p *SimilarityProjection) startJob(database, cause string) *similarityJob {
	job, _ := p.startOrJoin(context.Background(), database, cause)
	return job
}

// failureOutdated reports whether f was for another generation, cohort or
// build policy (compared by value, not by config revision number: a revision
// bump with the same values keeps the backoff) than the current ones. What
// cannot be read counts as unchanged.
func (p *SimilarityProjection) failureOutdated(ctx context.Context, database string, f *similarityFailure) bool {
	if f.generation.Digest != "" {
		if current, err := p.store.CurrentGeneration(ctx, database); err == nil && current.Digest != f.generation.Digest {
			return true
		}
	}
	if f.cohort.Model != "" {
		if cohort, err := p.resolveCohort(ctx); err == nil && cohort != f.cohort {
			return true
		}
	}
	if f.policy != nil {
		if current, _, err := p.resolvePolicy(ctx); err == nil && current != *f.policy {
			return true
		}
	}
	return false
}

// settleFailureLocked, under p.mu as the job leaves p.jobs, keeps p.failed in
// step with how the job ended: a real failure is retained (returned); success,
// cancellation and supersession clear it.
func (p *SimilarityProjection) settleFailureLocked(job *similarityJob, err error) *similarityFailure {
	prev := p.failed[job.database]
	if err == nil || errors.Is(err, context.Canceled) || similarityIsStale(err) {
		delete(p.failed, job.database)
		return nil
	}
	f := &similarityFailure{database: job.database, operationID: job.operationID, cause: similarityErrorCause(err),
		rebuildCause: job.cause, err: err, at: time.Now(), attempt: 1, generation: job.generation, cohort: job.cohort, policy: job.policy}
	if prev != nil {
		f.attempt = prev.attempt + 1
	}
	f.retryAt = f.at.Add(similarityBackoff(f.attempt))
	if p.failed == nil {
		p.failed = map[string]*similarityFailure{}
	}
	p.failed[job.database] = f
	return f
}
