package palace

import "sort"

// Provenance: ported from gormlin-app internal/palace/similarity_record.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-port-manifest.v1.md §6. Read half only: the
// quarry's *SimilarityIndex.Neighborhood ordering,
// archive hiding on either endpoint, MinScore, ReciprocalOnly and Limit.
// SetNeighborhood, RemoveMemory, SetArchived and the per-source revision map
// are not admitted — a projection never writes (palace-similarity.v1.md,
// "State ownership"). This is now a pure function over the projection's own
// built state (a source's admitted records plus the View's archived flags)
// rather than a method on a mutable index; publication is the projection's
// own lock in similarity_projection.go.

// similarityVisibleRecords applies the read-time policy to one source's
// built records: archive hiding on either endpoint (unless IncludeArchived),
// MinScore, ReciprocalOnly, then deterministic score-descending/ID-ascending
// order and Limit. The returned slice is a fresh copy the caller may mutate
// or extend without disturbing the built state.
func similarityVisibleRecords(source int64, records []SimilarityRecord, archived map[int64]bool, opts SimilarityQueryOptions) []SimilarityRecord {
	if !opts.IncludeArchived && archived[source] {
		return nil
	}

	visible := make([]SimilarityRecord, 0, len(records))
	for _, record := range records {
		if !opts.IncludeArchived && archived[record.Target] {
			continue
		}
		if record.Score < opts.MinScore {
			continue
		}
		if opts.ReciprocalOnly && !record.Reciprocal {
			continue
		}
		visible = append(visible, record)
	}
	if len(visible) == 0 {
		return nil
	}

	sort.SliceStable(visible, func(i, j int) bool {
		if visible[i].Score != visible[j].Score {
			return visible[i].Score > visible[j].Score
		}
		return visible[i].Target < visible[j].Target
	})

	if opts.Limit > 0 && opts.Limit < len(visible) {
		visible = visible[:opts.Limit]
	}
	return visible
}
