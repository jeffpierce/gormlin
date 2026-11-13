package palace

// similarity_service.go — W-native query-only port. No quarry provenance
// header: dbmanager_similarity.go carries no read-side service, and the
// quarry's two read consumers named by the manifest
// (internal/agent/tools/palace/palace_similarity.go,
// internal/bridge/handlers/palace/similarity_handler.go) are behavioral
// reference only for the neighbors/stats shapes, not a port — the wire shape
// itself is internal/seam/palace_similarity.go's, this leaf's own new
// definition. No View, ViewSet or Generation leaves internal/palace
// (palace-projection-seam.v1.md). Wiring this service into the live tool
// registry and bridge handler dispatch is the tool-face contract's owner
// (rulings 26/46), not this leaf; see this leaf's port-completion requests.
//
// DIVERGENCE (recorded for the port manifest owner and the project lead): the wire
// reply's cohort-coverage fields — cohort_memories, cohort_archived,
// other_cohorts, unrecorded_provenance — are palace-index-coverage.v1.md's
// counts, meant to be read from that projection rather than counted here a
// second time (palace-similarity.v1.md, "Wire shape"). That projection has
// not landed yet (it is phase-2a work named as a gap in the seam rulings), so
// this service reports them as zero rather than fabricate or duplicate the
// count.

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SimilarityService is the similarity leaf's implementation of
// seam.PalaceSimilarityService. It holds a Store (to acquire a View for a
// freshness=current rebuild and to answer CurrentGeneration for the
// pull-based staleness check) and the SimilarityProjection that holds the
// built state.
type SimilarityService struct {
	store      *Store
	projection *SimilarityProjection
}

var _ seam.PalaceSimilarityService = (*SimilarityService)(nil)

// NewSimilarityService returns a query-only similarity service over store and
// projection. Neither may be nil.
func NewSimilarityService(store *Store, projection *SimilarityProjection) *SimilarityService {
	return &SimilarityService{store: store, projection: projection}
}

func similarityNormalizeFreshness(in seam.PalaceSimilarityFreshness) seam.PalaceSimilarityFreshness {
	if in == seam.PalaceSimilarityFreshnessCurrent {
		return seam.PalaceSimilarityFreshnessCurrent
	}
	return seam.PalaceSimilarityFreshnessStamped
}

// ensureFreshness applies the seam's pull-based freshness rule exactly once
// per served read: compare the built stamp against CurrentGeneration; a
// mismatch marks the built state Stale; freshness=current then rebuilds (or
// refuses) before serving, while freshness=stamped serves the (possibly
// stale) built answer and names it honestly
// (palace-projection-seam.v1.md, "Lifetime").
//
// RULING 4 — A COHORT OR CONFIG CHANGE IS A DISCARD, NEVER A STALE-AS-READY.
// The Generation comparison above only covers the snapshot BYTES. BuiltUnder is
// the other half: "the configuration they were read with: the cohort a dense arm
// scanned and the config revision its knobs came from... a cohort or config
// change is a discard and a rebuild, never a stale-as-ready: that state was
// computed under inputs that no longer exist" (projection.go's BuiltUnder).
//
// That distinction is what makes `palace.similarity` safe to make live. A stale
// GENERATION is derived state that was correct for older bytes, so a
// freshness=stamped read may serve it and name the Generation it is true of. A
// changed POLICY is different in kind: every score, every rank, every margin and
// the whole retained set were produced by a threshold and a top-K that are no
// longer the configured ones, and there is no revision on the wire a consumer
// could read those numbers as true of. Serving them at any freshness would be
// asserting an unobserved state, so this path DISCARDS the built state outright:
// a stamped read then honestly reports `empty` rather than a policy nobody
// selected, and a current read rebuilds.
//
// The same reasoning covers the cohort. A built state scanned under a superseded
// embedding model is not "older neighbors"; it is neighbors of vectors the
// current cohort would never have scored together.
func (s *SimilarityService) ensureFreshness(ctx context.Context, database string, freshness seam.PalaceSimilarityFreshness) error {
	if s.store == nil {
		return projectionUnavailable("The Palace similarity service has no store.", CauseProjectionUnavailable)
	}
	current, err := s.store.CurrentGeneration(ctx, database)
	if err != nil {
		return err
	}
	if s.projection.builtUnderChanged(ctx, database) {
		s.projection.Discard(database)
	}
	built, state, _ := s.projection.Stamp(database)
	stale := state == ProjectionEmpty || built.Digest != current.Digest
	if stale && state == ProjectionReady {
		s.projection.markStale(database)
	}
	if freshness != seam.PalaceSimilarityFreshnessCurrent || !stale {
		return nil
	}
	view, err := s.store.AcquireView(ctx, database)
	if err != nil {
		return err
	}
	defer view.Release()
	return s.projection.Rebuild(ctx, view)
}

func similarityWireGeneration(g Generation) seam.PalaceSimilarityGeneration {
	return seam.PalaceSimilarityGeneration{Sequence: g.Sequence, Digest: g.Digest, GraphRevision: g.GraphRevision}
}

func similarityWireCohort(c VectorCohort) seam.PalaceSimilarityCohort {
	return seam.PalaceSimilarityCohort{Model: c.Model, InputScheme: c.InputScheme, ModelDigest: c.ModelDigest, Dimensions: c.Dimensions}
}

func similarityWirePolicy(p SimilarityPolicy) seam.PalaceSimilarityPolicy {
	return seam.PalaceSimilarityPolicy{Threshold: p.Threshold, TopK: p.TopK, Margin: p.Margin, RequireReciprocal: p.RequireReciprocal}
}

// SimilarityNeighbors implements seam.PalaceSimilarityService.
func (s *SimilarityService) SimilarityNeighbors(ctx context.Context, in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	if err := similarityValidNeighborsRequest(in); err != nil {
		return seam.PalaceSimilarityNeighborsReply{}, err
	}
	freshness := similarityNormalizeFreshness(in.Freshness)
	if err := s.ensureFreshness(ctx, in.Database, freshness); err != nil {
		return seam.PalaceSimilarityNeighborsReply{}, err
	}

	limit := in.Limit
	if limit <= 0 {
		limit = 20
	}
	unlimited := SimilarityQueryOptions{IncludeArchived: in.IncludeArchived, MinScore: in.MinScore, ReciprocalOnly: in.ReciprocalOnly}
	all, stamp, ok := s.projection.readNeighborhood(in.Database, in.MemoryID, unlimited)
	if !ok {
		return seam.PalaceSimilarityNeighborsReply{Database: in.Database, State: string(ProjectionEmpty)}, nil
	}
	total := len(all)
	page := all
	if limit < total {
		page = all[:limit]
	}

	wire := make([]seam.PalaceSimilarityRecord, 0, len(page))
	for _, record := range page {
		wire = append(wire, seam.PalaceSimilarityRecord{TargetID: record.Target, Score: record.Score, Rank: record.Rank, Reciprocal: record.Reciprocal, Margin: record.Margin})
	}
	return seam.PalaceSimilarityNeighborsReply{
		Database:       in.Database,
		Generation:     similarityWireGeneration(stamp.generation),
		Cohort:         similarityWireCohort(stamp.builtUnder.Cohort),
		Policy:         similarityWirePolicy(stamp.policy),
		ConfigRevision: stamp.builtUnder.ConfigRevision,
		State:          string(stamp.state),
		BuiltAt:        similarityFormatBuiltAt(stamp),
		Records:        wire,
		Total:          total,
		Returned:       len(wire),
	}, nil
}

// SimilarityStats implements seam.PalaceSimilarityService.
func (s *SimilarityService) SimilarityStats(ctx context.Context, in seam.PalaceSimilarityStatsRequest) (seam.PalaceSimilarityStatsReply, error) {
	if in.Database == "" {
		return seam.PalaceSimilarityStatsReply{}, projectionRefused("A Palace similarity stats request must name a database.", "projection_database_invalid")
	}
	freshness := similarityNormalizeFreshness(in.Freshness)
	if err := s.ensureFreshness(ctx, in.Database, freshness); err != nil {
		return seam.PalaceSimilarityStatsReply{}, err
	}

	stats, stamp, ok := s.projection.readStats(in.Database)
	if !ok {
		return seam.PalaceSimilarityStatsReply{Database: in.Database, State: string(ProjectionEmpty)}, nil
	}
	return seam.PalaceSimilarityStatsReply{
		Database:       in.Database,
		Generation:     similarityWireGeneration(stamp.generation),
		Cohort:         similarityWireCohort(stamp.builtUnder.Cohort),
		Policy:         similarityWirePolicy(stamp.policy),
		ConfigRevision: stamp.builtUnder.ConfigRevision,
		State:          string(stamp.state),
		BuiltAt:        similarityFormatBuiltAt(stamp),
		Sources:        stats.Sources,
		Records:        stats.Records,
		Reciprocal:     stats.Reciprocal,
		Entries:        stamp.entries,
		ApproxBytes:    stamp.approxBytes,
		RebuildMillis:  stamp.rebuildMS,
	}, nil
}

func similarityFormatBuiltAt(stamp similarityReadStamp) string {
	if stamp.builtAt.IsZero() {
		return ""
	}
	return stamp.builtAt.UTC().Format(time.RFC3339Nano)
}

func similarityValidNeighborsRequest(in seam.PalaceSimilarityNeighborsRequest) error {
	if in.Database == "" {
		return projectionRefused("A Palace similarity neighbors request must name a database.", "projection_database_invalid")
	}
	if in.MemoryID <= 0 {
		return projectionRefused("A Palace similarity neighbors request must name a positive memory_id.", "projection_memory_id_invalid")
	}
	if in.Limit < 0 || in.Limit > 100 {
		return projectionRefused("A Palace similarity neighbors request's limit must be 1..100.", "projection_limit_invalid")
	}
	if in.MinScore != in.MinScore { // NaN check without importing math for one comparison
		return projectionRefused("A Palace similarity neighbors request's min_score must be finite.", "projection_min_score_invalid")
	}
	return nil
}
