package palace

// similarity_async.go — Gormlin-native. A full similarity build never runs on
// a caller's path (gormlin_bugs:580, jeff:228): a read that finds no usable
// state starts (or joins) one background build per database, waits at most
// similarityReadWait for it, and otherwise answers at once with the typed
// degraded state (seam.PalaceSimilarityDegradation: cause, phase, progress,
// operation id). The build runs under the projection's own lifetime, so a
// caller that gives up throws nothing away; only Close and Discard stop it.
// The build first tries the saved copy (similarity_persist.go), publishes at
// the generation it read even if writes landed meanwhile (then the write hook
// catches it up), and saves what it built.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// similarityReadWait is how long a read waits for a running build before it
// answers with the degraded state. A small palace builds within it.
var similarityReadWait = 500 * time.Millisecond

// similarityProgressEvery is the INFO progress cadence of a long build.
var similarityProgressEvery = 5 * time.Second

// similarityBuildHold is nil outside tests; a test sets it to hold a build
// just before its kernel runs, to observe reads while it is in flight.
var similarityBuildHold func(ctx context.Context) error

// similarityBuildNeeded is rebuildHeld's answer when only a full build (off the
// caller's path) can bring the state current; cause names why.
type similarityBuildNeeded struct{ cause string }

func (e *similarityBuildNeeded) Error() string {
	return "the Palace similarity projection needs a full build: " + e.cause
}

func similarityNeedsBuild(err error) (string, bool) {
	var need *similarityBuildNeeded
	if errors.As(err, &need) {
		return need.cause, true
	}
	return "", false
}

// similarityJob is one database's background build.
type similarityJob struct {
	database, cause, operationID string
	started                      time.Time
	done                         chan struct{}
	cancel                       context.CancelFunc
	progress                     similarityProgress
	phase                        atomic.Value      // string
	err                          error             // set before done closes
	generation                   Generation        // what the build read; set by jobWork, read by runJob
	cohort                       VectorCohort      // likewise
	policy                       *SimilarityPolicy // the policy the build resolved; nil until it is read
}

func (j *similarityJob) phaseName() string {
	phase, _ := j.phase.Load().(string)
	return phase
}

// wait reports whether the job finished within d (or before ctx ended).
func (j *similarityJob) wait(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-j.done:
		return true
	case <-ctx.Done():
	case <-timer.C:
	}
	return false
}

func (j *similarityJob) degradation(answer string) *seam.PalaceSimilarityDegradation {
	d := &seam.PalaceSimilarityDegradation{Mode: seam.PalaceSimilarityDegradationBuilding, Cause: j.cause, Phase: j.phaseName(),
		OperationID: j.operationID, RowsDone: j.progress.rowsDone.Load(), RowsTotal: j.progress.rowsTotal.Load(),
		ElapsedMS: time.Since(j.started).Milliseconds(), Answer: answer}
	if total := j.progress.pairsTotal.Load(); total > 0 {
		d.Percent = float64(int64(1000*float64(j.progress.pairsDone.Load())/float64(total))) / 10
	}
	return d
}

// noteRetired records why database's state was retired, for the build that
// replaces it.
func (p *SimilarityProjection) noteRetired(database, cause string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.retired == nil {
		p.retired = map[string]string{}
	}
	p.retired[database] = cause
}

func (p *SimilarityProjection) jobFor(database string) *similarityJob {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.jobs[database]
}

// launchJob starts the background build of database, or returns the running
// one (callers use startOrJoin, similarity_async_retain.go). A retained failure
// whose backoff has not run out is returned instead, unless it is the failure
// startOrJoin saw and found outdated. (nil, nil) means the projection is closed.
func (p *SimilarityProjection) launchJob(database, cause string, seen *similarityFailure, outdated bool) (*similarityJob, *similarityFailure) {
	p.mu.Lock()
	if p.closed || p.store == nil {
		p.mu.Unlock()
		return nil, nil
	}
	if job := p.jobs[database]; job != nil {
		p.mu.Unlock()
		return job, nil
	}
	if f := p.failed[database]; f != nil {
		if f == seen && outdated {
			delete(p.failed, database) // another generation or cohort: a fresh attempt
		} else if time.Now().Before(f.retryAt) {
			p.mu.Unlock()
			return nil, f
		}
	}
	if retired := p.retired[database]; retired != "" && cause == "not_built" {
		cause = retired // the state a read retired names why it is gone
	}
	delete(p.retired, database)
	ctx, cancel := context.WithCancel(context.Background())
	raw := make([]byte, 6)
	_, _ = rand.Read(raw)
	job := &similarityJob{database: database, cause: cause, operationID: "simbuild-" + hex.EncodeToString(raw),
		started: time.Now(), done: make(chan struct{}), cancel: cancel}
	job.phase.Store("starting")
	if p.jobs == nil {
		p.jobs = map[string]*similarityJob{}
	}
	p.jobs[database] = job
	p.jobsRunning.Add(1)
	p.mu.Unlock()
	go p.runJob(ctx, job)
	return job, nil
}

func (p *SimilarityProjection) runJob(ctx context.Context, job *similarityJob) {
	defer p.jobsRunning.Done()
	stopProgress := p.logJobProgress(job)
	err := p.jobWork(ctx, job)
	stopProgress()
	p.mu.Lock()
	if p.jobs[job.database] == job {
		delete(p.jobs, job.database)
	}
	job.err = err
	failure := p.settleFailureLocked(job, err) // retained in the same step the job leaves p.jobs
	p.mu.Unlock()
	close(job.done)
	job.cancel()
	if err == nil {
		p.followUp(job.database)
		return
	}
	level, outcome := "error", "failed"
	extra := []any{"operation_id", job.operationID, "rebuild_cause", job.cause, "phase", job.phaseName(), "effect", "no similarity state published"}
	if failure != nil { // the one ERROR of this failed build; reads never log it again
		extra = append(extra[:6], "error_cause", failure.cause, "attempt", failure.attempt, "retry_after_ms", time.Until(failure.retryAt).Milliseconds(),
			"effect", "no similarity state published; reads answer the retained failure until the retry, or a changed generation or cohort")
	}
	switch {
	case errors.Is(err, context.Canceled):
		level, outcome = "info", "cancelled"
	case similarityIsStale(err):
		level, outcome = "debug", "superseded"
	}
	p.diagnostic(level, "projection_build", job.database, Generation{Database: job.database}, job.started, outcome, err.Error(),
		extra...)
}

// jobWork loads or builds the state, publishes it and saves it.
func (p *SimilarityProjection) jobWork(ctx context.Context, job *similarityJob) error {
	view, err := p.store.AcquireView(ctx, job.database)
	if err != nil {
		return err
	}
	defer view.Release()
	job.generation = view.Generation()
	policy, revision, err := p.resolvePolicy(ctx)
	if err != nil {
		return err
	}
	job.policy = &policy
	cohort, err := p.resolveCohort(ctx)
	if err != nil {
		return err
	}
	job.cohort = cohort
	job.phase.Store("loading")
	built, how := p.loadSaved(ctx, job, view, cohort, policy)
	if built == nil {
		job.phase.Store("building")
		return p.buildAndPublish(ctx, job, view, policy, revision, cohort, how)
	}
	job.phase.Store("publishing")
	gate, leave, err := p.enterRebuild(ctx, job.database)
	if err != nil {
		return err
	}
	err = p.publishMaintained(ctx, gate, view, built, policy, revision, cohort, true)
	leave()
	if err != nil {
		return err
	}
	if how != "saved_exact" {
		p.saveBuilt(job.database, built)
	} else {
		p.mu.Lock()
		built.savedDigest = built.generation.Digest
		p.mu.Unlock()
	}
	return nil
}

// buildAndPublish is the full build: the in-memory state by the parallel
// kernel, or the temporary-file backing above the in-memory bound.
func (p *SimilarityProjection) buildAndPublish(ctx context.Context, job *similarityJob, view View, policy SimilarityPolicy, revision uint64, cohort VectorCohort, loadOutcome string) error {
	database, generation := view.Database(), view.Generation()
	corpus, err := similarityCorpusMaintained(ctx, view, cohort)
	if err != nil {
		return err
	}
	if !similarityInMemoryFits(len(corpus.ids), policy) {
		corpus = nil
		job.phase.Store("building_file_backed")
		return p.rebuildHeld(ctx, view, false)
	}
	workers := similarityBuildWorkers(len(corpus.ids))
	pairs := int64(len(corpus.ids)) * int64(max(len(corpus.ids)-1, 0)) / 2
	p.diagnostic("info", "projection_build", database, generation, job.started, "started", "",
		"operation_id", job.operationID, "rebuild_cause", job.cause, "saved_copy", loadOutcome, "sources", len(corpus.ids),
		"pairs", pairs, "workers", workers, "top_k", policy.TopK, "threshold", policy.Threshold)
	if hold := similarityBuildHold; hold != nil {
		if err := hold(ctx); err != nil {
			return err
		}
	}
	lists, err := similarityAllPairs(ctx, corpus, policy, workers, &job.progress)
	if err != nil {
		return err
	}
	built := similarityBuiltFromRaw(corpus, similarityRawByID(corpus, lists), policy)
	built.builtAt, built.rebuildMillis = time.Now().UTC(), time.Since(job.started).Milliseconds()
	job.phase.Store("publishing")
	gate, leave, err := p.enterRebuild(ctx, database)
	if err != nil {
		return err
	}
	err = p.publishMaintained(ctx, gate, view, built, policy, revision, cohort, true)
	leave()
	if err != nil {
		return err
	}
	p.diagnostic("info", "projection_rebuild", database, generation, job.started, "ok", "",
		"mode", "full", "rebuild_cause", job.cause, "operation_id", job.operationID, "published_state", string(built.state),
		"cohort_model", cohort.Model, "cohort_dimensions", cohort.Dimensions, "sources", len(corpus.ids), "pairs", pairs,
		"workers", workers, "lists", built.stats.Sources, "records", built.stats.Records, "approx_bytes", built.approxBytes,
		"in_memory", true, "rebuild_ms", built.rebuildMillis)
	p.saveBuilt(database, built)
	return nil
}

// followUp hands a state that is behind the Store to the write hook, once the
// job is gone: the hook skips a database while its build runs, so a write
// that landed during the build is caught up here.
func (p *SimilarityProjection) followUp(database string) {
	p.mu.Lock()
	b := p.built[database]
	p.mu.Unlock()
	if b == nil || b.corpus == nil {
		return
	}
	current, err := p.store.CurrentGeneration(context.Background(), database)
	if err == nil && current.Digest != b.generation.Digest {
		p.noteWritten(database)
	}
}
