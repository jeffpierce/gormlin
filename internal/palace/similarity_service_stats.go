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
	unbuilt := func(degradation *seam.PalaceSimilarityDegradation) (seam.PalaceSimilarityStatsReply, error) {
		return seam.PalaceSimilarityStatsReply{Database: in.Database, State: similarityUnbuiltState(degradation, freshness), Degradation: degradation}, nil
	}
	rounds := newSimilarityReadRounds() // every continue spends from the read's one budget (bugs:561)
	for {
		unit.Count("read_attempts", 1)
		selected, ok, degradation, err := s.selectForRead(ctx, in.Database, freshness, "stats", rounds)
		if err != nil {
			return seam.PalaceSimilarityStatsReply{}, err
		}
		if !ok {
			return unbuilt(degradation)
		}
		degraded = degradation
		var finish func()
		_, stats, _, finish, ok, err = s.projection.readSelected(ctx, in.Database, selected, 0, SimilarityQueryOptions{})
		finish()
		if err != nil {
			return seam.PalaceSimilarityStatsReply{}, err
		}
		if !ok {
			if rounds.supersede() {
				return unbuilt(s.projection.unansweredRead(in.Database, "stats", "the selected state was replaced on every attempt", selected.stamp.generation, nil, rounds))
			}
			continue
		}
		if degraded != nil {
			stamp = selected.stamp
			break
		}
		confirmed, ok, err := s.confirmSelection(ctx, in.Database, selected, freshness)
		if err != nil {
			return seam.PalaceSimilarityStatsReply{}, err
		}
		if !ok && confirmed.identity != 0 && rounds.spent() { // a write landed on every round: the stats read answer, stale
			stamp = confirmed.stamp
			degraded = s.projection.staleBoundRead(in.Database, "stats", confirmed.stamp.generation, rounds, "previous_state",
				"writes kept landing between selection and confirmation; the state read answers, stale")
			break
		}
		if !ok {
			if rounds.supersede() {
				return unbuilt(s.projection.unansweredRead(in.Database, "stats", "the selected state was replaced on every attempt", selected.stamp.generation, nil, rounds))
			}
			continue
		}
		selected = confirmed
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
