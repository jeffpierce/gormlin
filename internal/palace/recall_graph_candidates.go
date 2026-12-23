package palace

import (
	"context"
	"sort"
)

// graphStageQueryCandidates rescores the eligible pool against the current
// query. The same generation's pool is sorted before rebuilding its artifacts.
func graphStageQueryCandidates(ctx context.Context, view View, pool map[int64]Memory, cohort VectorCohort, query string, vector []float32) (map[int64]FusedCandidate, error) {
	if len(pool) == 0 {
		return nil, nil
	}
	ordered := make([]Memory, 0, len(pool))
	for _, m := range pool {
		ordered = append(ordered, m)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	stats := NewFieldStats()
	stats.Rebuild(ordered)
	anchors := NewAnchorIndex()
	anchors.Rebuild(ordered)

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
