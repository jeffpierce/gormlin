package palace

// similarity_service_stats.go - SimilarityService.stats, split from
// similarity_service.go at the function boundary for the 300-line limit.

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// stats answers SimilarityStats (similarity_service_unit.go), which owns the
// read's unit event.
func (s *SimilarityService) stats(ctx context.Context, unit *diag.Unit, in seam.PalaceSimilarityStatsRequest) (seam.PalaceSimilarityStatsReply, error) {
	if in.Database == "" {
		return seam.PalaceSimilarityStatsReply{}, projectionRefused("A Palace similarity stats request must name a database.", "projection_database_invalid")
	}
	freshness := similarityNormalizeFreshness(in.Freshness)
	var stats SimilarityStats
	var stamp similarityReadStamp
	var degraded *seam.PalaceSimilarityDegradation
	for {
		unit.Count("read_attempts", 1)
		selected, ok, degradation, err := s.selectForRead(ctx, in.Database, freshness, "stats")
		if err != nil {
			return seam.PalaceSimilarityStatsReply{}, err
		}
		if !ok {
			state := string(ProjectionEmpty)
			if degradation != nil && freshness == seam.PalaceSimilarityFreshnessCurrent {
				state = string(ProjectionRebuilding)
			}
			return seam.PalaceSimilarityStatsReply{Database: in.Database, State: state, Degradation: degradation}, nil
		}
		degraded = degradation
		var finish func()
		_, stats, _, finish, ok, err = s.projection.readSelected(ctx, in.Database, selected, 0, SimilarityQueryOptions{})
		finish()
		if err != nil {
			return seam.PalaceSimilarityStatsReply{}, err
		}
		if !ok {
			continue
		}
		if degraded != nil {
			stamp = selected.stamp
			break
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
		Degradation:    degraded,
	}, nil
}
