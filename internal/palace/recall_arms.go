package palace

// Provenance: ported from gormlin-app internal/palace/recall_v2.go at commit
// db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21). Named split of
// recall_options.go for CLAUDE.md's 300-line bound, by stage rather than by line
// count: this file is STAGE 4's ARM ADAPTERS — the exact-anchor arm's pool-bound
// lookup, the search-method name the page reports, and the per-arm bound.
// recall_options.go keeps stage 0 (admission) and recall_pool.go stage 2 (the
// candidate pool). Same header, same seam adaptation and same divergences as
// recall_options.go.
//
// Adaptation at the type seam: the arm adapters read the stage-2 pool
// (map[int64]Memory) instead of the quarry's *Memory pointers out of an Engine.
//
// divergences:
//   - recallSingleFilterDense is not ported: DenseCandidates (recall_dense.go)
//     already takes the stage-2 pool and truncates to the arm bound, so the
//     quarry's second pass over *Memory pointers has nothing left to filter.

import "sort"

// recallAnchorCandidates is the exact-anchor arm's adapter, ported from the
// quarry's recallSingleAnchorCandidates. It parses the query, looks up pool
// members only, orders by ascending ID, truncates, then assigns rank by
// position. It invents no score.
func recallAnchorCandidates(index *AnchorIndex, query string, pool map[int64]Memory, limit int) []AnchorCandidate {
	anchors := Parse(query)
	if len(anchors) == 0 || index == nil {
		return nil
	}
	ids := index.Lookup(anchors)
	kinds := make(map[int64]AnchorKind, len(ids))
	for _, anchor := range anchors {
		for _, id := range index.LookupAnchor(anchor) {
			if _, member := pool[id]; !member {
				continue
			}
			if _, assigned := kinds[id]; !assigned {
				kinds[id] = anchor.Kind
			}
		}
	}
	ranked := make([]AnchorCandidate, 0, len(ids))
	for _, id := range ids {
		if _, member := pool[id]; !member {
			continue
		}
		ranked = append(ranked, AnchorCandidate{ID: id, Kind: kinds[id]})
	}
	sort.Slice(ranked, func(i, j int) bool { return ranked[i].ID < ranked[j].ID })
	if limit > 0 && len(ranked) > limit {
		ranked = ranked[:limit]
	}
	for i := range ranked {
		ranked[i].Rank = i + 1
	}
	return ranked
}

// recallSearchMethod names which arms the call actually had available, ported
// verbatim.
func recallSearchMethod(query string, vector []float32) string {
	switch {
	case query != "" && len(vector) > 0:
		return "hybrid"
	case len(vector) > 0:
		return "semantic"
	default:
		return "keyword"
	}
}

// recallArmLimit is the stage-4 arm bound: limit times three, with an overflow
// falling back to the final limit rather than a negative bound.
func recallArmLimit(limit int) int {
	armLimit := limit * 3
	if armLimit < limit {
		return limit
	}
	return armLimit
}
