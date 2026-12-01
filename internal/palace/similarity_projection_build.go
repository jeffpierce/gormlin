package palace

// similarity_projection_build.go — Gormlin-native; rebuildHeld, split out of
// similarity_projection_rebuild.go when the per-write incremental path landed
// (Jeff 2026-12-01 12:45 PT, Option C). One entry point serves both a full
// rebuild and a catch-up: with reuse, a published in-memory state built under
// the same policy values and cohort is brought to the held View by
// similarityIncremental; anything else is a full rebuild whose receipt names
// its cause. A configuration revision that moved without changing the policy
// values is a catch-up and a restamp, never an O(n^2) rebuild.

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (p *SimilarityProjection) rebuildHeld(ctx context.Context, view View, reuse bool) error {
	if p == nil || view == nil {
		return projectionUnavailable("The Palace similarity projection is unavailable.", CauseProjectionUnavailable)
	}
	if p.store == nil {
		return projectionUnavailable("The Palace similarity projection has no Store for temporary backing.", CauseProjectionUnavailable)
	}
	started, database, generation := time.Now(), view.Database(), view.Generation()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	gate, leave, err := p.enterRebuild(ctx, database)
	if err != nil {
		p.diagnostic("warn", "projection_rebuild", database, generation, started, "unavailable", err.Error())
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
	var prior *similarityBuilt
	if reuse {
		p.mu.Lock()
		b := p.built[database]
		live := !gate.discarded && b != nil && b.policy == policy && b.builtUnder.Cohort == cohort
		current := live && b.generation.Digest == generation.Digest && b.builtUnder.ConfigRevision == revision
		if live && b.fingerprints != nil {
			prior = b
		}
		p.mu.Unlock()
		if current {
			return nil
		}
	}
	fallback := ""
	if prior != nil {
		next, receipt, err := similarityIncremental(ctx, view, cohort, policy, prior)
		if err != nil {
			p.diagnostic("warn", "projection_incremental", database, generation, started, "unavailable", err.Error())
			return err
		}
		if receipt.fallback == "" {
			next.builtAt, next.rebuildMillis = prior.builtAt, prior.rebuildMillis
			if err := p.publishSimilarity(ctx, gate, view, next, nil, policy, revision, cohort, coverageOwner, started); err != nil {
				p.diagnostic("warn", "projection_incremental", database, generation, started, "unpublished", err.Error())
				return err
			}
			// The per-write receipt (contract item 1): which memories changed,
			// how many list entries moved, and how many lists were rescanned.
			p.diagnostic("info", "projection_incremental", database, generation, started, "ok", "",
				"config_revision", revision, "memories", similarityFirstIDs(receipt.memories, 16),
				"changed", receipt.changed, "pending_vector", receipt.pendingVector,
				"neighbors_added", receipt.added, "neighbors_removed", receipt.removed,
				"affected_sources", receipt.affected, "elapsed_ms", similarityElapsedMS(started),
				"sources", next.stats.Sources, "records", next.stats.Records)
			return nil
		}
		fallback = receipt.fallback
	}
	cause := similarityRebuildCause(reuse, prior, fallback)

	var built *similarityBuilt
	var file *similarityFileState
	cohortSize := 0
	corpus, err := newSimilarityCorpus(ctx, view, cohort, false)
	if err != nil {
		p.diagnostic("warn", "projection_rebuild", database, generation, started, "unavailable", err.Error())
		return err
	}
	cohortSize = len(corpus.ids) + corpus.archived + corpus.excluded + corpus.unusable
	if similarityInMemoryFits(len(corpus.ids), policy) {
		built, err = similarityBuildInMemory(ctx, corpus, policy)
	} else {
		var stats SimilarityStats
		var entries int
		file, stats, entries, cohortSize, err = p.buildSimilarityFile(ctx, view, cohort, policy)
		if file != nil {
			built = &similarityBuilt{policy: policy, state: ProjectionReady, entries: entries,
				approxBytes: file.retainedBytes, stats: stats, file: file}
		}
	}
	corpus = nil
	if err != nil {
		p.diagnostic("warn", "projection_rebuild", database, generation, started, "unavailable", err.Error())
		return err
	}
	built.builtAt, built.rebuildMillis = time.Now().UTC(), time.Since(started).Milliseconds()
	if err := p.publishSimilarity(ctx, gate, view, built, file, policy, revision, cohort, coverageOwner, started); err != nil {
		return err
	}
	p.diagnostic("info", "projection_rebuild", database, generation, started, "ok", "",
		"mode", "full", "rebuild_cause", cause,
		"config_revision", revision, "cohort_model", cohort.Model, "cohort_dimensions", cohort.Dimensions,
		"cohort_size", cohortSize, "sources", built.stats.Sources, "records", built.stats.Records,
		"entries", built.entries, "approx_bytes", built.approxBytes, "in_memory", file == nil,
		"rebuild_ms", built.rebuildMillis)
	return nil
}

// publishSimilarity captures coverage against the held View, re-reads every
// input, and swaps the state in only if nothing moved underneath. file is the
// temporary backing of built, if any; it is closed when publication fails.
func (p *SimilarityProjection) publishSimilarity(ctx context.Context, gate *similarityRebuildGate, view View, built *similarityBuilt,
	file *similarityFileState, policy SimilarityPolicy, revision uint64, cohort VectorCohort, coverageOwner *IndexCoverage, started time.Time) error {
	database, generation := view.Database(), view.Generation()
	published := false
	defer func() {
		if !published {
			p.closeSimilarityFile(file)
		}
	}()
	var coverage *seam.PalaceScopedIndexCoverageReply
	if coverageOwner != nil {
		releaseMemory, reserveErr := tryReserveSimilarityMemory(ctx, similarityWorkingReserve)
		if reserveErr != nil {
			p.diagnostic("warn", "projection_rebuild", database, generation, started, "unavailable", reserveErr.Error())
			return reserveErr
		}
		var err error
		if file != nil {
			err = similarityWriteCapturedCoverage(ctx, coverageOwner, view, cohort, revision, file.session.dir)
			file.hasCoverage = err == nil
		} else {
			coverage, err = similarityCaptureCoverage(ctx, coverageOwner, view, cohort, revision)
		}
		releaseMemory()
		if err != nil {
			return err
		}
	}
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
	if currentPolicy != policy || currentRevision != revision || currentCohort != cohort {
		return similarityRebuildStale()
	}
	if err := p.checkGeneration(ctx, database, generation); err != nil {
		return err
	}
	built.generation, built.builtUnder = generation, BuiltUnder{Cohort: cohort, ConfigRevision: revision}
	built.policy, built.state, built.coverage = policy, ProjectionReady, coverage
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
	p.nextIdentity++
	built.identity = p.nextIdentity
	retired := p.retireSimilarityLocked(p.built[database])
	if p.built == nil {
		p.built = make(map[string]*similarityBuilt)
	}
	p.built[database] = built
	p.mu.Unlock()
	published = true
	p.closeSimilarityFile(retired)
	return nil
}
