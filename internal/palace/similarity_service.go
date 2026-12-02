package palace

// similarity_service.go — Gormlin-native query-only port. No provenance
// header: dbmanager_similarity.go carries no read-side service, and the
// earlier implementation's two read consumers
// (internal/agent/tools/palace/palace_similarity.go,
// internal/bridge/handlers/palace/similarity_handler.go) are behavioral
// reference only for the neighbors/stats shapes, not a port — the wire shape
// itself is internal/seam/palace_similarity.go's, this leaf's own new
// definition. No View, ViewSet or Generation leaves internal/palace. Wiring
// this service into the live tool registry and bridge handler dispatch
// belongs to the tool-face owner, not this leaf.
//
// DIVERGENCE (recorded for the project lead): the wire reply's
// cohort-coverage fields — cohort_memories, cohort_archived,
// other_cohorts, unrecorded_provenance — are the index-coverage
// projection's counts, meant to be read from that projection rather than
// counted here a second time. That projection had not landed when this
// service was written, so this service reports them as zero rather than
// fabricate or duplicate the count.

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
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

func similarityWireGeneration(g Generation) seam.PalaceSimilarityGeneration {
	return seam.PalaceSimilarityGeneration{Sequence: g.Sequence, Digest: g.Digest, GraphRevision: g.GraphRevision}
}

func similarityWireCohort(c VectorCohort) seam.PalaceSimilarityCohort {
	return seam.PalaceSimilarityCohort{Model: c.Model, InputScheme: c.InputScheme, ModelDigest: c.ModelDigest, Dimensions: c.Dimensions}
}

func similarityWirePolicy(p SimilarityPolicy) seam.PalaceSimilarityPolicy {
	return seam.PalaceSimilarityPolicy{Threshold: p.Threshold, TopK: p.TopK, Margin: p.Margin, RequireReciprocal: p.RequireReciprocal}
}

// similarityClampLogger returns the logger the limit-clamp receipt uses: the
// projection's, else the store's, else the process default, so a clamp that the
// reply reports in limit_adjustment is never silent in the log.
func (s *SimilarityService) similarityClampLogger() *slog.Logger {
	if s.projection != nil && s.projection.log != nil {
		return s.projection.log
	}
	if s.store != nil && s.store.log != nil {
		return s.store.log
	}
	return slog.Default()
}

// neighbors answers SimilarityNeighbors (similarity_service_unit.go), which
// owns the read's unit event.
func (s *SimilarityService) neighbors(ctx context.Context, unit *diag.Unit, in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	requestedLimit := in.Limit
	if in.Limit < 0 {
		in.Limit = 1
	} else if in.Limit > 100 {
		in.Limit = 100
	}
	if in.Limit != requestedLimit {
		clampLog := s.similarityClampLogger()
		clampLog.Info("palace similarity limit clamped", "module", "palace_similarity",
			"database", in.Database, "memory_id", in.MemoryID, "decision_point", "similarity_limit",
			"requested_limit", requestedLimit, "applied_limit", in.Limit,
			"cause", "projection_limit_invalid", "effect", "neighbors query continues", "receipt", true)
	}
	var limitAdjustment *seam.PalaceLimitAdjustment
	if in.Limit != requestedLimit {
		limitAdjustment = &seam.PalaceLimitAdjustment{Parameter: "limit", Requested: requestedLimit, Applied: in.Limit}
	}
	if err := similarityValidNeighborsRequest(in); err != nil {
		return seam.PalaceSimilarityNeighborsReply{}, err
	}
	freshness := similarityNormalizeFreshness(in.Freshness)
	var all []SimilarityRecord
	var stamp similarityReadStamp
	var coverage *seam.PalaceScopedIndexCoverageReply
	var finishRead func()
	unlimited := SimilarityQueryOptions{IncludeArchived: in.IncludeArchived, MinScore: in.MinScore, ReciprocalOnly: in.ReciprocalOnly}
	for {
		unit.Count("read_attempts", 1)
		selected, ok, err := s.selectForRead(ctx, in.Database, freshness)
		if err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		if !ok {
			return seam.PalaceSimilarityNeighborsReply{Database: in.Database, State: string(ProjectionEmpty), LimitAdjustment: limitAdjustment}, nil
		}
		all, _, coverage, finishRead, ok, err = s.projection.readSelected(ctx, in.Database, selected, in.MemoryID, unlimited)
		if err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		if !ok {
			finishRead()
			continue
		}
		if selected.onDemand {
			view, err := s.store.AcquireView(ctx, in.Database)
			if err != nil {
				finishRead()
				return seam.PalaceSimilarityNeighborsReply{}, err
			}
			held := view.Generation()
			if held.Database != selected.stamp.generation.Database || held.Digest != selected.stamp.generation.Digest {
				view.Release()
				finishRead()
				// The old neighborhood was too large to retain and the Store
				// cannot reacquire its view. Rebuild against the current view;
				// the returned stamp must name that new generation.
				freshness = seam.PalaceSimilarityFreshnessCurrent
				continue
			}
			var flags map[int64]bool
			stop := unit.Stage("on_demand_scan")
			all, flags, err = similarityScanSource(ctx, view, selected.stamp.builtUnder.Cohort, selected.stamp.policy, in.MemoryID)
			stop()
			view.Release()
			if err != nil {
				finishRead()
				return seam.PalaceSimilarityNeighborsReply{}, err
			}
			all = similarityVisibleRecords(in.MemoryID, all, flags, unlimited)
			current, stillSelected := s.projection.selectBuilt(in.Database)
			if !stillSelected || current.identity != selected.identity {
				finishRead()
				continue
			}
			if freshness == seam.PalaceSimilarityFreshnessCurrent {
				if err = s.projection.checkGeneration(ctx, in.Database, held); similarityIsStale(err) {
					finishRead()
					continue
				} else if err != nil {
					finishRead()
					return seam.PalaceSimilarityNeighborsReply{}, err
				}
			}
		}
		selected, ok, err = s.confirmSelection(ctx, in.Database, selected, freshness)
		if err != nil {
			finishRead()
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		if !ok {
			finishRead()
			continue
		}
		stamp = selected.stamp
		break
	}

	limit := in.Limit
	if limit <= 0 {
		limit = 20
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
	reply := seam.PalaceSimilarityNeighborsReply{
		Database:        in.Database,
		LimitAdjustment: limitAdjustment,
		Generation:      similarityWireGeneration(stamp.generation),
		Cohort:          similarityWireCohort(stamp.builtUnder.Cohort),
		Policy:          similarityWirePolicy(stamp.policy),
		ConfigRevision:  stamp.builtUnder.ConfigRevision,
		State:           string(stamp.state),
		BuiltAt:         similarityFormatBuiltAt(stamp),
		Records:         wire,
		Total:           total,
		Returned:        len(wire),
	}
	similarityApplyCoverage(&reply, coverage)
	finishRead()
	return reply, nil
}

// stats answers SimilarityStats (similarity_service_unit.go), which owns the
// read's unit event.
func (s *SimilarityService) stats(ctx context.Context, unit *diag.Unit, in seam.PalaceSimilarityStatsRequest) (seam.PalaceSimilarityStatsReply, error) {
	if in.Database == "" {
		return seam.PalaceSimilarityStatsReply{}, projectionRefused("A Palace similarity stats request must name a database.", "projection_database_invalid")
	}
	freshness := similarityNormalizeFreshness(in.Freshness)
	var stats SimilarityStats
	var stamp similarityReadStamp
	for {
		unit.Count("read_attempts", 1)
		selected, ok, err := s.selectForRead(ctx, in.Database, freshness)
		if err != nil {
			return seam.PalaceSimilarityStatsReply{}, err
		}
		if !ok {
			return seam.PalaceSimilarityStatsReply{Database: in.Database, State: string(ProjectionEmpty)}, nil
		}
		var finish func()
		_, stats, _, finish, ok, err = s.projection.readSelected(ctx, in.Database, selected, 0, SimilarityQueryOptions{})
		finish()
		if err != nil {
			return seam.PalaceSimilarityStatsReply{}, err
		}
		if !ok {
			continue
		}
		selected, ok, err = s.confirmSelection(ctx, in.Database, selected, freshness)
		if err != nil {
			return seam.PalaceSimilarityStatsReply{}, err
		}
		if !ok {
			continue
		}
		stamp = selected.stamp
		break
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
	if in.MinScore != in.MinScore { // NaN check without importing math for one comparison
		return projectionRefused("A Palace similarity neighbors request's min_score must be finite.", "projection_min_score_invalid")
	}
	return nil
}
