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
	var degraded *seam.PalaceSimilarityDegradation
	var chosen similaritySelection
	unlimited := SimilarityQueryOptions{IncludeArchived: in.IncludeArchived, MinScore: in.MinScore, ReciprocalOnly: in.ReciprocalOnly}
	unbuilt := func(degradation *seam.PalaceSimilarityDegradation) (seam.PalaceSimilarityNeighborsReply, error) {
		if degradation != nil {
			unit.Set("degradation", degradation.Mode)
			unit.Set("build_operation_id", degradation.OperationID)
		}
		return seam.PalaceSimilarityNeighborsReply{Database: in.Database, State: similarityUnbuiltState(degradation, freshness), LimitAdjustment: limitAdjustment,
			Records: []seam.PalaceSimilarityRecord{}, Degradation: degradation}, nil
	}
	// Every continue below spends from the read's one budget (bugs:561).
	rounds := newSimilarityReadRounds()
	for {
		unit.Count("read_attempts", 1)
		selected, ok, degradation, err := s.selectForRead(ctx, in.Database, freshness, "neighbors", rounds)
		if err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		if !ok {
			return unbuilt(degradation)
		}
		degraded = degradation
		all, _, coverage, finishRead, ok, err = s.projection.readSelected(ctx, in.Database, selected, in.MemoryID, unlimited)
		if err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		if !ok {
			finishRead()
			if rounds.supersede() {
				return unbuilt(s.projection.unansweredRead(in.Database, "neighbors", "the selected state was replaced on every attempt", selected.stamp.generation, nil, rounds))
			}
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
				// the returned stamp must name that new generation. Under a
				// degradation, or with the budget spent, nothing would change.
				if degraded != nil || rounds.spent() {
					return unbuilt(s.projection.unansweredRead(in.Database, "neighbors", "an on-demand state cannot answer a generation whose View is gone", selected.stamp.generation, degraded, rounds))
				}
				rounds.n++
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
				if rounds.supersede() {
					return unbuilt(s.projection.unansweredRead(in.Database, "neighbors", "the selected state was replaced on every attempt", selected.stamp.generation, nil, rounds))
				}
				continue
			}
			if freshness == seam.PalaceSimilarityFreshnessCurrent {
				if err = s.projection.checkGeneration(ctx, in.Database, held); similarityIsStale(err) {
					finishRead()
					if rounds.supersede() {
						return unbuilt(s.projection.unansweredRead(in.Database, "neighbors", "writes kept landing during the on-demand scan", selected.stamp.generation, nil, rounds))
					}
					continue
				} else if err != nil {
					finishRead()
					return seam.PalaceSimilarityNeighborsReply{}, err
				}
			}
		}
		if degraded != nil {
			// The earlier state answers while a full build runs; it is named
			// rebuilding, never confirmed as current.
			stamp, chosen = selected.stamp, selected
			break
		}
		confirmed, ok, err := s.confirmSelection(ctx, in.Database, selected, freshness)
		if err != nil {
			finishRead()
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		if !ok && confirmed.identity != 0 && rounds.spent() {
			// A write landed during this read on every round: the records read
			// answer, stale, as selectForRead's bound does.
			stamp, chosen = confirmed.stamp, confirmed
			degraded = s.projection.staleBoundRead(in.Database, "neighbors", confirmed.stamp.generation, rounds, "previous_state",
				"writes kept landing between selection and confirmation; the state read answers, stale")
			break
		}
		if !ok {
			finishRead()
			if rounds.supersede() {
				return unbuilt(s.projection.unansweredRead(in.Database, "neighbors", "the selected state was replaced on every attempt", selected.stamp.generation, nil, rounds))
			}
			continue
		}
		selected = confirmed
		stamp, chosen = selected.stamp, selected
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

	wire := similarityWireRecords(page)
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
		Degradation:     degraded,
	}
	if coverage == nil && degraded == nil {
		coverage = s.projection.coverageAt(ctx, in.Database, chosen)
	}
	similarityApplyCoverage(&reply, coverage)
	finishRead()
	return reply, nil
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
