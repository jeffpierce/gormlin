package palace

// similarity_incremental.go — Gormlin-native. Option C (Jeff 2026-12-01 12:45
// PT): keep the similarity PROJECTION (no stored similarity rows) and keep it
// current per write, so a read right after a write needs no O(n^2) rebuild.
// The update itself is similarity_maintain.go (what changed, by identity) and
// similarity_delta.go (the rows it touches); this file keeps the in-memory
// bound and the small receipt helpers they share.

import "time"

// similarityInMemoryLimit is the retained-entry bound under which a database's
// state is held in memory (and therefore maintained incrementally). Above it
// the existing temporary-file backing is used and every change is a rebuild.
func similarityInMemoryFits(sources int, policy SimilarityPolicy) bool {
	if policy.TopK <= 0 {
		return true
	}
	entries := int64(sources) * int64(policy.TopK)
	bytes := entries*similarityBytesPerRecord + int64(sources)*(similaritySourceOverheadBytes+16)
	return entries <= ProjectionMaxEntries && bytes <= ProjectionMaxRetainedBytes/2
}

// similarityListDelta counts targets that entered and left one source's list.
func similarityListDelta(before, after []SimilarityRecord) (added, removed int) {
	old := make(map[int64]bool, len(before))
	for _, record := range before {
		old[record.Target] = true
	}
	for _, record := range after {
		if old[record.Target] {
			delete(old, record.Target)
		} else {
			added++
		}
	}
	return added, len(old)
}

func similarityFirstIDs(ids []int64, limit int) []int64 {
	if len(ids) > limit {
		return ids[:limit]
	}
	return ids
}

func similarityElapsedMS(started time.Time) int64 { return time.Since(started).Milliseconds() }
