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
	case "debug":
		p.log.Debug("palace similarity projection", args...)
	case "error":
		p.log.Error("palace similarity projection", args...)
	default:
		p.log.Info("palace similarity projection", args...)
	}
}
