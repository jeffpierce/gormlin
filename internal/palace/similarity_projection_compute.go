package palace

import "context"

// similarityComputeHeld keeps one shaped top-K list per source when it fits.
// Above the retention budget it discards the partial cache and makes a second,
// bounded-space pass to obtain exact stats; neighborhoods are read on demand.
func similarityComputeHeld(ctx context.Context, view View, cohort VectorCohort, policy SimilarityPolicy) (map[int64][]SimilarityRecord, map[int64]bool, SimilarityStats, int, int64, bool, int, error) {
	return similarityComputeHeldLimit(ctx, view, cohort, policy, ProjectionMaxEntries, ProjectionMaxRetainedBytes)
}

func similarityComputeHeldLimit(ctx context.Context, view View, cohort VectorCohort, policy SimilarityPolicy, maxEntries int, maxBytes int64) (map[int64][]SimilarityRecord, map[int64]bool, SimilarityStats, int, int64, bool, int, error) {
	neighbors := make(map[int64][]SimilarityRecord)
	archived := make(map[int64]bool)
	entries, cohortSize := 0, 0
	var bytes int64
	var scanErr error
	overflow := false
	excluded, err := similarityAuthorityExcluded(ctx, view)
	if err != nil {
		return nil, nil, SimilarityStats{}, 0, 0, false, 0, err
	}
	err = view.EachVector(ctx, cohort, func(id int64, _ []float32, _ bool) bool {
		cohortSize++
		if scanErr = memoryContext(ctx); scanErr != nil {
			return false
		}
		if policy.TopK <= 0 {
			return true
		}
		records, flags, err := similarityScanShaped(ctx, view, cohort, policy, id, excluded)
		if err != nil {
			scanErr = err
			return false
		}
		if len(records) == 0 {
			return true
		}
		addedFlags := 0
		for key := range flags {
			if _, ok := archived[key]; !ok {
				addedFlags++
			}
		}
		nextEntries := entries + len(records)
		nextBytes := bytes + int64(cap(records))*similarityBytesPerRecord + similaritySourceOverheadBytes + int64(addedFlags)*32
		if nextEntries > maxEntries || nextBytes > maxBytes {
			overflow = true
			return false
		}
		neighbors[id], entries, bytes = records, nextEntries, nextBytes
		for key, flag := range flags {
			archived[key] = flag
		}
		return true
	})
	if err != nil {
		return nil, nil, SimilarityStats{}, 0, 0, false, 0, err
	}
	if scanErr != nil {
		return nil, nil, SimilarityStats{}, 0, 0, false, 0, scanErr
	}
	if overflow {
		neighbors, archived = nil, nil
		stats, count, err := similarityComputeUncached(ctx, view, cohort, policy)
		return nil, nil, stats, 0, 0, true, count, err
	}
	// Mark against all shaped lists before reciprocal-only filtering changes any.
	for source, records := range neighbors {
		if err := memoryContext(ctx); err != nil {
			return nil, nil, SimilarityStats{}, 0, 0, false, 0, err
		}
		for i := range records {
			for _, reverse := range neighbors[records[i].Target] {
				if reverse.Target == source {
					records[i].Reciprocal = true
					break
				}
			}
		}
	}
	stats := SimilarityStats{}
	entries = 0
	for source, records := range neighbors {
		if err := memoryContext(ctx); err != nil {
			return nil, nil, SimilarityStats{}, 0, 0, false, 0, err
		}
		if policy.RequireReciprocal {
			kept := records[:0]
			for _, record := range records {
				if record.Reciprocal {
					kept = append(kept, record)
				}
			}
			records = kept
		}
		if len(records) == 0 {
			delete(neighbors, source)
			continue
		}
		neighbors[source] = records
		stats.Sources++
		stats.Records += len(records)
		entries += len(records)
		for _, record := range records {
			if record.Reciprocal {
				stats.Reciprocal++
			}
		}
	}
	return neighbors, archived, stats, entries, bytes, false, cohortSize, nil
}

func similarityComputeUncached(ctx context.Context, view View, cohort VectorCohort, policy SimilarityPolicy) (SimilarityStats, int, error) {
	stats, count := SimilarityStats{}, 0
	var scanErr error
	err := view.EachVector(ctx, cohort, func(id int64, _ []float32, _ bool) bool {
		count++
		if scanErr = memoryContext(ctx); scanErr != nil {
			return false
		}
		records, _, err := similarityScanSource(ctx, view, cohort, policy, id)
		if err != nil {
			scanErr = err
			return false
		}
		if len(records) == 0 {
			return true
		}
		stats.Sources++
		stats.Records += len(records)
		for _, record := range records {
			if record.Reciprocal {
				stats.Reciprocal++
			}
		}
		return true
	})
	if err != nil {
		return SimilarityStats{}, 0, err
	}
	if scanErr != nil {
		return SimilarityStats{}, 0, scanErr
	}
	return stats, count, memoryContext(ctx)
}
