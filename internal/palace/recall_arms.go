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

import (
	"sort"
	"time"
)

// anchorMatch is one exact name of the query, its place in the query and every
// pool member carrying it.
type anchorMatch struct {
	name  anchorIdentity
	place int
	ids   []int64
}

// recallAnchorMatches looks each of the query's exact names up once, pool
// members only, in query order. Nothing is chosen or cut here: how common a
// name is can only be said over every database a call reads.
func recallAnchorMatches(index *AnchorIndex, query string, pool map[int64]Memory) []anchorMatch {
	if index == nil {
		return nil
	}
	var matches []anchorMatch
	seen := map[anchorIdentity]bool{}
	for place, anchor := range Parse(query) {
		name := anchorIdentity{Kind: anchor.Kind, Normalized: anchor.Normalized}
		if seen[name] {
			continue
		}
		seen[name] = true
		var ids []int64
		for _, id := range index.LookupAnchor(anchor) {
			if _, member := pool[id]; member {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			matches = append(matches, anchorMatch{name: name, place: place, ids: ids})
		}
	}
	return matches
}

// rankAnchorMatches keeps, per memory, the rarest name it carries with how many
// memories share that name; the first in the query wins a tie. The rarest names
// come first, then the newest memory, then the highest ID, so the bound drops
// the least telling matches. matches holds each name once, in query order.
func rankAnchorMatches(matches []anchorMatch, limit int, created func(id int64) time.Time) []AnchorCandidate {
	best := map[int64]AnchorCandidate{}
	for _, match := range matches {
		for _, id := range match.ids {
			if held, ok := best[id]; !ok || len(match.ids) < held.Shared {
				best[id] = AnchorCandidate{ID: id, Kind: match.name.Kind, Shared: len(match.ids)}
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
		if left, right := created(ranked[i].ID), created(ranked[j].ID); !left.Equal(right) {
			return left.After(right)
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

// poolCreated reads when a memory of one database's pool was written.
func poolCreated(pool map[int64]Memory) func(int64) time.Time {
	return func(id int64) time.Time { return pool[id].CreatedAt }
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
