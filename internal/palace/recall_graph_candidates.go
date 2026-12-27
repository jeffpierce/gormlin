package palace

import (
	"context"
)

// graphStageQueryCandidates rescores the eligible pool against the current
// query with the statistics and anchors the corpus built over that same pool,
// not a rebuild of them per call.
func graphStageQueryCandidates(ctx context.Context, view View, pool map[int64]Memory, stats *FieldStats, anchors *AnchorIndex, cohort VectorCohort, query string, vector []float32) (map[int64]FusedCandidate, error) {
	if len(pool) == 0 {
		return nil, nil
	}
	lexical := BM25FCandidates(stats, pool, query, 0)
	anchorRanked := rankAnchorMatches(recallAnchorMatches(anchors, query, pool), 0, poolCreated(pool))
	dense, err := DenseCandidates(ctx, view, cohort, pool, vector, len(pool))
	if err != nil {
		return nil, err
	}
	fused := FuseRRF(FusionArms{Lexical: lexical, Anchor: anchorRanked, Dense: dense})
	candidates := make(map[int64]FusedCandidate, len(fused))
	for _, candidate := range fused {
		candidates[candidate.ID] = candidate
	}
	return candidates, nil
}
