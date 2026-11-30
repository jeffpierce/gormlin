package palace

// similarity_projection_rebuild.go — Gormlin-native; split from
// similarity_projection.go at the Rebuild function boundary to stay at or
// below the 300-line file limit. No provenance
// header: not a port. It keeps only the pure parts of the
// earlier implementation's similarity manager —
// finishSimilarityNeighborhood's shared ordering/TopK/margin/rank shaping and
// projectEngineSimilarity's whole-database pipeline — re-expressed as
// Projection.Rebuild over a View (acquire, compute unlocked, publish under
// the projection's own lock), with Stamp returning BuiltUnder.

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// resolvePolicy reads the live palace.similarity.* knobs, falling back to the
// v1 contract defaults at revision 0 when no reader is wired.
func (p *SimilarityProjection) resolvePolicy(ctx context.Context) (SimilarityPolicy, uint64, error) {
	if p.policy == nil {
		return DefaultSimilarityPolicy(), 0, nil
	}
	return p.policy(ctx)
}

// resolveCohort reads the caller's pinned embedding profile
// (seam.PalaceEmbeddingProfile) exactly as semantic retrieval's
// compatibility gate does — this projection never invents one. With no reader
// wired it reads the network-free persisted pin for the configured model,
// exactly as the composition root's reader does. Nothing is embedded to learn a
// cohort and no digest is observed (jeff 2026-11-27 14:58).
func (p *SimilarityProjection) resolveCohort(ctx context.Context) (VectorCohort, error) {
	if p.cohort != nil {
		return p.cohort(ctx)
	}
	if p.store == nil {
		return VectorCohort{}, projectionUnavailable("The Palace similarity projection has no store.", CauseProjectionUnavailable)
	}
	cfg, _, err := p.store.configuredEmbeddingProfile(ctx)
	if err != nil {
		return VectorCohort{}, err
	}
	cohort, _ := PinnedCohortFromStore(p.store, cfg.Model)
	if !cohortComplete(cohort) {
		return VectorCohort{}, projectionUnavailable("The Palace similarity cohort is not resolved: no index run or embed receipt records the configured embedding model's dimensions on this host.", CauseProjectionUnavailable)
	}
	return cohort, nil
}

// Rebuild derives a complete summary against one held View. Small results are
// retained; larger neighborhoods are recomputed from the matching held view.
func (p *SimilarityProjection) Rebuild(ctx context.Context, view View) error {
	return p.rebuildHeld(ctx, view, false)
}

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
	if reuse {
		p.mu.Lock()
		b := p.built[database]
		matches := !gate.discarded && b != nil && b.generation.Digest == generation.Digest &&
			b.builtUnder == (BuiltUnder{Cohort: cohort, ConfigRevision: revision}) && b.policy == policy
		p.mu.Unlock()
		if matches {
			return nil
		}
	}

	var neighbors map[int64][]SimilarityRecord
	var archived map[int64]bool
	var stats SimilarityStats
	var entries, cohortSize int
	var approxBytes int64
	var onDemand bool
	var file *similarityFileState
	file, stats, entries, cohortSize, err = p.buildSimilarityFile(ctx, view, cohort, policy)
	if file != nil {
		approxBytes = file.retainedBytes
	}
	if err != nil {
		p.diagnostic("warn", "projection_rebuild", database, generation, started, "unavailable", err.Error())
		return err
	}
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
	elapsed := time.Since(started)
	built := &similarityBuilt{
		generation: generation, builtUnder: BuiltUnder{Cohort: cohort, ConfigRevision: revision},
		policy: policy, state: ProjectionReady, neighbors: neighbors, archived: archived,
		entries: entries, approxBytes: approxBytes,
		onDemand: onDemand, stats: stats, builtAt: time.Now().UTC(), rebuildMillis: elapsed.Milliseconds(),
		file: file, coverage: coverage,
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
	p.diagnostic("info", "projection_rebuild", database, generation, started, "ok", "",
		"config_revision", revision, "cohort_model", cohort.Model, "cohort_dimensions", cohort.Dimensions,
		"cohort_size", cohortSize, "sources", stats.Sources, "records", stats.Records,
		"entries", entries, "approx_bytes", built.approxBytes, "on_demand", onDemand)
	return nil
}

func (p *SimilarityProjection) checkGeneration(ctx context.Context, database string, held Generation) error {
	if err := memoryContext(ctx); err != nil {
		return err
	}
	if p.store == nil {
		return nil
	}
	current, err := p.store.CurrentGeneration(ctx, database)
	if err != nil {
		return err
	}
	if current.Database != held.Database || current.Digest != held.Digest {
		return similarityRebuildStale()
	}
	return nil
}

// diagnostic logs the seam's projection_rebuild/projection_read operations
// under the registered debug module palace.similarity
// (internal/seam/modules.go), which a selection of its ancestor "palace" also
// enables. Memory subjects, content, keywords, vectors and credential
// material never appear.
func (p *SimilarityProjection) diagnostic(level, operation, database string, generation Generation, started time.Time, outcome, cause string, extra ...any) {
	if p == nil || p.log == nil {
		return
	}
	args := []any{"module", string(seam.ModulePalaceSimilarity), "operation", operation, "projection", "similarity",
		"database", database, "generation_sequence", generation.Sequence,
		"generation_digest", projectionDigestPrefix(generation.Digest), "graph_revision", generation.GraphRevision,
		"duration_ms", time.Since(started).Milliseconds(), "outcome", outcome, "cause", cause}
	args = append(args, extra...)
	switch level {
	case "warn":
		p.log.Warn("palace similarity projection", args...)
	case "error":
		p.log.Error("palace similarity projection", args...)
	default:
		p.log.Info("palace similarity projection", args...)
	}
}
