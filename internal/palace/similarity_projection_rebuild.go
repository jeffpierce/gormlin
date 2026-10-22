package palace

// similarity_projection_rebuild.go — W-native; split from
// similarity_projection.go at the Rebuild function boundary to stay at or
// below CLAUDE.md's 300-line file size (named here per that rule). No quarry
// provenance header: not a port. It keeps only the pure parts of the
// quarry's internal/palace/dbmanager_similarity.go —
// finishSimilarityNeighborhood's shared ordering/TopK/margin/rank shaping and
// projectEngineSimilarity's whole-database pipeline — re-expressed as
// Projection.Rebuild over a View (acquire, compute unlocked, publish under
// the projection's own lock), with Stamp returning BuiltUnder (ruling 4), per
// contracts/catalog/palace-port-manifest.v1.md §6.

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
// (seam.PalaceEmbeddingProfile) exactly as palace-semantic-retrieval.v1.md's
// compatibility gate does — this projection never invents one
// (palace-projection-seam.v1.md, VectorReader).
func (p *SimilarityProjection) resolveCohort(ctx context.Context) (VectorCohort, error) {
	if p.cohort != nil {
		return p.cohort(ctx)
	}
	if p.store == nil {
		return VectorCohort{}, projectionUnavailable("The Palace similarity projection has no store.", CauseProjectionUnavailable)
	}
	_, profile, err := p.store.captureIndexProfile(ctx)
	if err != nil {
		return VectorCohort{}, err
	}
	return VectorCohort{Model: profile.Model, InputScheme: profile.InputScheme, ModelDigest: profile.ModelDigest, Dimensions: profile.Dimensions}, nil
}

// Rebuild reads view and publishes the whole-database similarity projection
// stamped with view's Generation, following palace-similarity.v1.md's
// "Algorithm and determinism": walk EachVector for the pinned cohort into a
// candidate map (taking the archived flag from the View rather than a second
// Memory lookup — ruling 5); run the quarry pipeline unchanged — all-pairs
// cosine with a zero-norm source skipped and scores at or above Threshold
// admitted, sort score-descending then target-ID-ascending, cap at TopK,
// ApplySimilarityMarginPolicy, rank from 1, FilterSimilarityNeighborhoods then
// MarkReciprocal over the complete projection. Empty neighborhoods are
// omitted. Acquire (the caller's job), compute unlocked, then take this
// projection's own lock only to publish (palace-projection-seam.v1.md).
func (p *SimilarityProjection) Rebuild(ctx context.Context, view View) error {
	if p == nil || view == nil {
		return projectionUnavailable("The Palace similarity projection is unavailable.", CauseProjectionUnavailable)
	}
	started := time.Now()
	database := view.Database()
	generation := view.Generation()

	if err := memoryContext(ctx); err != nil {
		return err
	}

	policy, configRevision, err := p.resolvePolicy(ctx)
	if err != nil {
		p.diagnostic("warn", "projection_rebuild", database, generation, started, "unavailable", err.Error())
		return err
	}
	cohort, err := p.resolveCohort(ctx)
	if err != nil {
		p.diagnostic("warn", "projection_rebuild", database, generation, started, "unavailable", err.Error())
		return err
	}

	candidates := make(map[int64][]float32, similarityMaxCohortVectors)
	archived := make(map[int64]bool, similarityMaxCohortVectors)
	exceeded := false
	scanErr := view.EachVector(ctx, cohort, func(id int64, vector []float32, isArchived bool) bool {
		if len(candidates) >= similarityMaxCohortVectors {
			exceeded = true
			return false
		}
		// Copy: the yielded slice is the snapshot's own backing array and must
		// not be retained past Release (palace-projection-seam.v1.md,
		// VectorReader).
		candidates[id] = append([]float32(nil), vector...)
		archived[id] = isArchived
		return true
	})
	if scanErr != nil {
		p.diagnostic("warn", "projection_rebuild", database, generation, started, "unavailable", scanErr.Error())
		return scanErr
	}
	if exceeded {
		err := projectionUnavailable("The Palace similarity cohort exceeds its 8,000-vector rebuild bound.", CauseProjectionBoundExceeded)
		p.diagnostic("warn", "projection_rebuild", database, generation, started, "error", CauseProjectionBoundExceeded, "cohort_size", similarityMaxCohortVectors+1)
		return err
	}

	scanned := ScanVectors(candidates, policy)
	shaped := make([]SimilarityNeighborhood, 0, len(scanned))
	for _, nb := range scanned {
		records := ApplySimilarityMarginPolicy(nb.Records, policy)
		if len(records) == 0 {
			continue
		}
		for i := range records {
			records[i].Rank = i + 1
		}
		shaped = append(shaped, SimilarityNeighborhood{Source: nb.Source, Records: records})
	}
	final := MarkReciprocal(FilterSimilarityNeighborhoods(shaped, policy))

	neighbors := make(map[int64][]SimilarityRecord, len(final))
	entries := 0
	for _, nb := range final {
		if len(nb.Records) == 0 {
			continue
		}
		neighbors[nb.Source] = nb.Records
		entries += len(nb.Records)
	}
	approxBytes := int64(entries)*similarityBytesPerRecord + int64(len(neighbors))*similaritySourceOverheadBytes
	if entries > ProjectionMaxEntries || approxBytes > ProjectionMaxRetainedBytes {
		err := projectionUnavailable("The Palace similarity projection exceeds its retention bound.", CauseProjectionBoundExceeded)
		p.diagnostic("warn", "projection_rebuild", database, generation, started, "error", CauseProjectionBoundExceeded, "entries", entries, "approx_bytes", approxBytes)
		return err
	}

	elapsed := time.Since(started)
	if elapsed > similarityRebuildCeiling {
		// The scan already ran; a partial result is never published as
		// complete (palace-projection-seam.v1.md, "Bounds"), so the finished
		// computation is discarded rather than trimmed or served stale.
		err := projectionUnavailable("The Palace similarity rebuild exceeded its 60-second ceiling.", CauseProjectionBoundExceeded)
		p.diagnostic("warn", "projection_rebuild", database, generation, started, "error", CauseProjectionBoundExceeded, "cohort_size", len(candidates))
		return err
	}
	if err := memoryContext(ctx); err != nil {
		// Cancelled: leave the previous state intact and publish nothing
		// partial (palace-projection-seam.v1.md, "Lifetime").
		return err
	}

	built := &similarityBuilt{
		generation:    generation,
		builtUnder:    BuiltUnder{Cohort: cohort, ConfigRevision: configRevision},
		policy:        policy,
		state:         ProjectionReady,
		neighbors:     neighbors,
		archived:      archived,
		entries:       entries,
		approxBytes:   approxBytes,
		builtAt:       time.Now().UTC(),
		rebuildMillis: elapsed.Milliseconds(),
	}
	p.mu.Lock()
	p.built[database] = built
	p.mu.Unlock()

	p.diagnostic("info", "projection_rebuild", database, generation, started, "ok", "",
		"config_revision", configRevision, "cohort_model", cohort.Model, "cohort_dimensions", cohort.Dimensions,
		"cohort_size", len(candidates), "sources", len(neighbors), "records", entries, "entries", entries, "approx_bytes", approxBytes)
	return nil
}

// diagnostic logs the seam's projection_rebuild/projection_read operations
// under the registered debug module palace.similarity
// (internal/seam/modules.go), which a selection of its ancestor "palace" also
// enables. Memory subjects, content, keywords, vectors and credential
// material never appear (palace-similarity.v1.md, "Diagnostics").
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
