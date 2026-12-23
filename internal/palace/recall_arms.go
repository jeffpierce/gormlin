package palace

// Provenance: ported from the earlier implementation (2026-09-21). Named split of
// recall_options.go for the 300-line file limit, by stage rather than by line
// count: this file is STAGE 4's ARM ADAPTERS — the exact-anchor arm's pool-bound
// lookup, the search-method name the page reports, and the per-arm bound.
// recall_options.go keeps stage 0 (admission) and recall_pool.go stage 2 (the
// candidate pool). Same header, same seam adaptation and same divergences as
// recall_options.go.
//
// Adaptation at the type seam: the arm adapters read the stage-2 pool
// (map[int64]Memory) instead of the earlier implementation's *Memory pointers out of an Engine.
//
// divergences:
//   - recallSingleFilterDense is not ported: DenseCandidates (recall_dense.go)
//     already takes the stage-2 pool and truncates to the arm bound, so the
//     earlier second pass over *Memory pointers has nothing left to filter.

import "sort"

// recallAnchorCandidates is the exact-anchor arm's adapter, ported from the
// earlier implementation's recallSingleAnchorCandidates. It parses the query, looks up pool
// members only and keeps, per memory, the rarest name it matched with how many
// pool members share that name. The rarest names come first and the newest
// memory breaks a tie, so the bound drops the least telling matches.
func recallAnchorCandidates(index *AnchorIndex, query string, pool map[int64]Memory, limit int) []AnchorCandidate {
	anchors := Parse(query)
	if len(anchors) == 0 || index == nil {
		return nil
	}
	ids := index.Lookup(anchors)
	best := make(map[int64]AnchorCandidate, len(ids))
	for _, anchor := range anchors {
		var members []int64
		for _, id := range index.LookupAnchor(anchor) {
			if _, member := pool[id]; member {
				members = append(members, id)
			}
		}
		for _, id := range members {
			if held, ok := best[id]; !ok || len(members) < held.Shared {
				best[id] = AnchorCandidate{ID: id, Kind: anchor.Kind, Name: anchor.Normalized, Shared: len(members)}
			}
		}
	}
	ranked := make([]AnchorCandidate, 0, len(best))
	for _, candidate := range best {
		ranked = append(ranked, candidate)
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Shared != ranked[j].Shared {
			return ranked[i].Shared < ranked[j].Shared
		}
		return ranked[i].ID > ranked[j].ID
	})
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
