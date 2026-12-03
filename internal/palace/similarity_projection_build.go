package palace

// similarity_projection_build.go — Gormlin-native; rebuildHeld. With reuse (the
// write hook, a current read, graph and recall traversal) it brings a
// maintained state to the held View in time proportional to what changed:
// nothing moved is a restamp, a narrower policy re-derives the published lists
// from the raw ones, changed vectors are scored row by row
// (similarity_maintain.go, similarity_delta.go). Anything that needs a full
// build answers similarityBuildNeeded, and the caller starts it off its own
// path (similarity_async.go). Without reuse it builds in full, by the parallel
// kernel: only the background job's file-backed build calls it so;
// Projection.Rebuild goes through rebuildExplicit (start-or-join) below.

import (
	"context"
	"time"
)

func (p *SimilarityProjection) rebuildHeld(ctx context.Context, view View, reuse bool) error {
	if p == nil || view == nil {
		return projectionUnavailable("The Palace similarity projection is unavailable.", CauseProjectionUnavailable)
	}
	if p.store == nil {
		return projectionUnavailable("The Palace similarity projection has no Store for temporary backing.", CauseProjectionUnavailable)
	}
	started := time.Now()
	stage := "unavailable"
	err := p.rebuildAttempt(ctx, view, reuse, started, &stage)
	p.attemptSettled(view.Database(), view.Generation(), started, reuse, stage, err)
	return err
}

// rebuildAttempt does the work of rebuildHeld. It logs only its successes; a
// failure sets its stage and is reported once, by attemptSettled
// (similarity_attempt_log.go), never as a WARN per attempt.
func (p *SimilarityProjection) rebuildAttempt(ctx context.Context, view View, reuse bool, started time.Time, stage *string) error {
	database, generation := view.Database(), view.Generation()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	gate, leave, err := p.enterRebuild(ctx, database)
	if err != nil {
		return err
	}
	defer leave()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return projectionUnavailable("The Palace similarity projection is closed.", CauseProjectionUnavailable)
	}
	gate.cancel = cancel
	coverageOwner := p.coverage
	b := p.built[database]
	p.mu.Unlock()
	if err := p.checkGeneration(ctx, database, generation); err != nil {
		return err
	}
	policy, revision, err := p.resolvePolicy(ctx)
	if err != nil {
		return err
	}
	cohort, err := p.resolveCohort(ctx)
	if err != nil {
		return err
	}
	if !reuse {
		return p.rebuildFull(ctx, gate, view, policy, revision, cohort, coverageOwner, started, stage)
	}
	switch {
	case b == nil || gate.discarded:
		return &similarityBuildNeeded{cause: "not_built"}
	case b.corpus == nil:
		return &similarityBuildNeeded{cause: "file_backed_state"}
	case b.builtUnder.Cohort != cohort:
		return &similarityBuildNeeded{cause: "cohort_changed"}
	case b.policy != policy && !similarityNarrows(b.policy, policy):
		return &similarityBuildNeeded{cause: "policy_widened"}
	case b.policy == policy && b.generation.Digest == generation.Digest && b.builtUnder.ConfigRevision == revision:
		return nil
	}
	prior, mode := b, "rows"
	if b.policy != policy {
		prior = similarityBuiltFromRaw(b.corpus, similarityNarrowRaw(b.raw, policy), policy)
		prior.generation, prior.builtAt, prior.rebuildMillis = b.generation, b.builtAt, b.rebuildMillis
		mode = "policy_rederived"
	}
	diff, err := similarityDiffAt(ctx, view, cohort, prior.corpus)
	if err != nil {
		return err
	}
	var next *similarityBuilt
	var receipt similarityDeltaReceipt
	if len(diff.changed) == 0 {
		next = p.restampOf(prior)
		if mode == "rows" {
			mode = "restamp"
		}
	} else {
		next, receipt, err = similarityApplyDelta(ctx, prior, len(prior.corpus.ids), diff.next, diff.changed, policy)
		if err != nil {
			return err
		}
		if receipt.fallback != "" {
			p.diagnostic("info", "projection_incremental", database, generation, started, "full_build_needed", receipt.fallback,
				"changed", receipt.changed, "memories", receipt.memories, "row_limit", similarityIncrementalMaxRows(len(diff.next.ids)))
			return &similarityBuildNeeded{cause: receipt.fallback}
		}
	}
	next.builtAt, next.rebuildMillis, next.savedDigest = prior.builtAt, prior.rebuildMillis, ""
	if err := p.publishMaintained(ctx, gate, view, next, policy, revision, cohort, false); err != nil {
		*stage = "unpublished"
		return err
	}
	diff.apply()
	// The per-write receipt (contract item 1): what changed and what it cost.
	p.diagnostic("info", "projection_incremental", database, generation, started, "ok", "",
		"mode", mode, "config_revision", revision, "diff", diff.method, "memories_walked", diff.walked,
		"changed", receipt.changed, "memories", receipt.memories, "rows_scored", receipt.rowsScored,
		"rows_rescanned", receipt.rowsRescanned, "lists_changed", receipt.listsChanged, "flag_rows", receipt.flagRows,
		"neighbors_added", receipt.added, "neighbors_removed", receipt.removed, "affected_sources", receipt.listsChanged,
		"elapsed_ms", similarityElapsedMS(started), "sources", next.stats.Sources, "records", next.stats.Records)
	return nil
}

// rebuildFull is the full build of rebuildHeld without reuse.
func (p *SimilarityProjection) rebuildFull(ctx context.Context, gate *similarityRebuildGate, view View, policy SimilarityPolicy, revision uint64,
	cohort VectorCohort, coverageOwner *IndexCoverage, started time.Time, stage *string) error {
	database, generation := view.Database(), view.Generation()
	corpus, err := similarityCorpusMaintained(ctx, view, cohort)
	if err != nil {
		return err
	}
	cohortSize := len(corpus.ids) + corpus.archived + corpus.excluded + corpus.unusable
	var built *similarityBuilt
	var file *similarityFileState
	workers := similarityBuildWorkers(len(corpus.ids))
	if similarityInMemoryFits(len(corpus.ids), policy) {
		lists, err := similarityAllPairs(ctx, corpus, policy, workers, nil)
		if err != nil {
			return err
		}
		built = similarityBuiltFromRaw(corpus, similarityRawByID(corpus, lists), policy)
	} else {
		corpus = nil
		var stats SimilarityStats
		var entries int
		file, stats, entries, cohortSize, err = p.buildSimilarityFile(ctx, view, cohort, policy)
		if err != nil {
			return err
		}
		built = &similarityBuilt{policy: policy, state: ProjectionReady, entries: entries, approxBytes: file.retainedBytes, stats: stats, file: file}
	}
	built.builtAt, built.rebuildMillis = time.Now().UTC(), time.Since(started).Milliseconds()
	if file != nil {
		err = p.publishSimilarity(ctx, gate, view, built, file, policy, revision, cohort, coverageOwner, started)
	} else {
		err = p.publishMaintained(ctx, gate, view, built, policy, revision, cohort, false)
	}
	if err != nil {
		*stage = "unpublished"
		return err
	}
	p.diagnostic("info", "projection_rebuild", database, generation, started, "ok", "",
		"mode", "full", "rebuild_cause", "rebuild_requested", "config_revision", revision, "cohort_model", cohort.Model,
		"cohort_dimensions", cohort.Dimensions, "cohort_size", cohortSize, "workers", workers, "sources", built.stats.Sources,
		"records", built.stats.Records, "entries", built.entries, "approx_bytes", built.approxBytes, "in_memory", file == nil,
		"rebuild_ms", built.rebuildMillis)
	if file == nil {
		p.saveBuilt(database, built)
	}
	return nil
}

// publishMaintained swaps in an in-memory state built from view. allowStale
// (a background build) publishes at view's generation even when writes landed
// meanwhile, marked stale for the write hook to catch up, rather than throw
// the build away; it never replaces a newer maintained state.
func (p *SimilarityProjection) publishMaintained(ctx context.Context, gate *similarityRebuildGate, view View, built *similarityBuilt,
	policy SimilarityPolicy, revision uint64, cohort VectorCohort, allowStale bool) error {
	database, generation := view.Database(), view.Generation()
	if err := memoryContext(ctx); err != nil {
		return err
	}
	currentPolicy, currentRevision, err := p.resolvePolicy(ctx)
	if err != nil {
		return err
	}
	currentCohort, err := p.resolveCohort(ctx)
	if err != nil {
		return err
	}
	if currentPolicy != policy || currentCohort != cohort || (!allowStale && currentRevision != revision) {
		return similarityRebuildStale()
	}
	state := ProjectionReady
	if err := p.checkGeneration(ctx, database, generation); err != nil {
		if !allowStale || !similarityIsStale(err) {
			return err
		}
		state = ProjectionStale
	}
	if currentRevision != revision {
		state = ProjectionStale
	}
	built.generation, built.builtUnder = generation, BuiltUnder{Cohort: cohort, ConfigRevision: revision}
	built.policy, built.state, built.coverage = policy, state, nil
	if built.builtAt.IsZero() {
		built.builtAt = time.Now().UTC()
	}
	p.mu.Lock()
	if p.closed || gate.discarded || p.epochs[database] != gate.epoch || ctx.Err() != nil {
		p.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		return similarityRebuildStale()
	}
	if old := p.built[database]; allowStale && old != nil && old.corpus != nil && old.policy == policy &&
		old.builtUnder.Cohort == cohort && old.generation.Sequence > generation.Sequence {
		p.mu.Unlock()
		return similarityRebuildStale()
	}
	p.nextIdentity++
	built.identity = p.nextIdentity
	retired := p.retireSimilarityLocked(p.built[database])
	if p.built == nil {
		p.built = make(map[string]*similarityBuilt)
	}
	p.built[database] = built
	p.mu.Unlock()
	p.closeSimilarityFile(retired)
	return nil
}

// restampOf is the new state value a restamp publishes: prior's immutable
// content (lists, raw, corpus, stats) under a fresh header. Every field a
// reader or a save writes in place on a published state (state, coverage,
// savedDigest, identity, file) is written under p.mu, so prior is copied under
// p.mu and those fields are left zero for publishMaintained to set. The
// published state itself is never written.
func (p *SimilarityProjection) restampOf(prior *similarityBuilt) *similarityBuilt {
	p.mu.Lock()
	next := *prior
	p.mu.Unlock()
	next.state, next.coverage, next.savedDigest, next.identity, next.file = ProjectionReady, nil, "", 0, nil
	return &next
}

// rebuildExplicit is Projection.Rebuild: it never builds beside the background
// job. It starts the build of the view's database or joins the one running
// (startOrJoin, similarity_async_retain.go) and waits for it, so one database
// has one build at a time. A retained failure still inside its backoff is
// answered as its typed refusal, with nothing started. The build reads the
// database's current generation, which is the view's unless a write landed.
func (p *SimilarityProjection) rebuildExplicit(ctx context.Context, view View) error {
	if p == nil || view == nil {
		return projectionUnavailable("The Palace similarity projection is unavailable.", CauseProjectionUnavailable)
	}
	if p.store == nil {
		return projectionUnavailable("The Palace similarity projection has no Store for temporary backing.", CauseProjectionUnavailable)
	}
	database, generation, started := view.Database(), view.Generation(), time.Now()
	job, failure := p.startOrJoin(ctx, database, "rebuild_requested")
	if job == nil {
		cause, err := "closed", projectionUnavailable("The Palace similarity projection is closed.", CauseProjectionUnavailable)
		if failure != nil {
			cause, err = "backoff", failure.refusal()
		}
		p.diagnostic("debug", "projection_rebuild", database, generation, started, "refused", cause,
			"effect", "an explicit rebuild started nothing; one build per database runs through start-or-join")
		return err
	}
	select {
	case <-job.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	p.diagnostic("debug", "projection_rebuild", database, generation, started, "joined", "",
		"operation_id", job.operationID, "rebuild_cause", job.cause, "job_failed", job.err != nil,
		"effect", "an explicit rebuild shares the background build instead of running its own")
	return job.err
}
