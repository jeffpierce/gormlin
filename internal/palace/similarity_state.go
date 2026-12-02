package palace

// similarity_state.go — Gormlin-native. A maintained similarity state is the
// raw (pre-margin) top-K list of every eligible source plus the eligible corpus
// it was scored from. Published neighbor lists are a pure function of the raw
// lists and the policy (margin admission, ranks, reciprocal flags), so a
// margin edit or a narrower policy re-derives them without scoring a pair, and
// the incremental update keeps the raw lists exact (similarity_maintain.go).
//
// The corpus keeps references to the vector arrays of the generation it was
// built at. Published engines are immutable and share every unchanged memory
// (engine_published.go), so this costs nothing for an unchanged vector; a
// replaced one is released at the next catch-up, a moment after its write.

import (
	"context"
	"math"
	"math/bits"
)

// similarityCorpusMaintained is newSimilarityCorpus for a state the projection
// keeps: it also records the identity of every memory (when the view is the
// Store's own) and the graph revision its exclusions were read at.
func similarityCorpusMaintained(ctx context.Context, view View, cohort VectorCohort) (*similarityCorpus, error) {
	corpus, err := newSimilarityCorpus(ctx, view, cohort, false)
	if err != nil {
		return nil, err
	}
	corpus.cohort, corpus.graphRevision = cohort, view.Generation().GraphRevision
	if memories, ok := similarityStoreMemories(view); ok {
		corpus.members = make(map[int64]*Memory, len(memories))
		for id, memory := range memories {
			if memory != nil && memory.ID == id {
				corpus.members[id] = memory
			}
		}
	}
	return corpus, memoryContext(ctx)
}

// similarityStoreMemories is the identity map of a Store view: every memory
// pointer of its immutable engine. ok is false for any other View.
func similarityStoreMemories(view View) (map[int64]*Memory, bool) {
	v, ok := view.(*storeView)
	if !ok {
		return nil, false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.released || v.snap == nil {
		return nil, false
	}
	return v.snap.Memories, true
}

// similarityShapeRaw is the tail of corpus.shape: margin admission and ranks.
func similarityShapeRaw(raw []similarityCandidate, policy SimilarityPolicy) []SimilarityRecord {
	if len(raw) == 0 {
		return nil
	}
	records := make([]SimilarityRecord, len(raw))
	for i, c := range raw {
		records[i] = SimilarityRecord{Target: c.target, Score: c.score}
	}
	records = ApplySimilarityMarginPolicy(records, policy)
	for k := range records {
		records[k].Rank = k + 1
	}
	return records
}

// similarityBuiltFromRaw publishes raw (keyed by source id) as a complete
// in-memory state over corpus.
func similarityBuiltFromRaw(corpus *similarityCorpus, raw map[int64][]similarityCandidate, policy SimilarityPolicy) *similarityBuilt {
	lists := make(map[int64][]SimilarityRecord, len(raw))
	for source, candidates := range raw {
		if records := similarityShapeRaw(candidates, policy); len(records) > 0 {
			lists[source] = records
		}
	}
	stats, entries := similarityMarkReciprocal(lists, policy)
	bytes := int64(len(corpus.ids)) * 16
	for _, records := range lists {
		bytes += similarityListBytes(records)
	}
	return &similarityBuilt{policy: policy, state: ProjectionReady, neighbors: lists, raw: raw, archived: map[int64]bool{},
		entries: entries, approxBytes: bytes, stats: stats, corpus: corpus}
}

// similarityRawByID keys a build's per-index lists by source id.
func similarityRawByID(corpus *similarityCorpus, lists [][]similarityCandidate) map[int64][]similarityCandidate {
	raw := make(map[int64][]similarityCandidate)
	for i, list := range lists {
		if len(list) > 0 {
			raw[corpus.ids[i]] = list
		}
	}
	return raw
}

func similarityListBytes(records []SimilarityRecord) int64 {
	if records == nil {
		return 0
	}
	return int64(cap(records))*similarityBytesPerRecord + similaritySourceOverheadBytes
}

// similarityListStats is one source's share of SimilarityStats, honoring
// RequireReciprocal exactly as similarityMarkReciprocal counts it.
func similarityListStats(records []SimilarityRecord, policy SimilarityPolicy) SimilarityStats {
	var stats SimilarityStats
	for _, record := range records {
		if policy.RequireReciprocal && !record.Reciprocal {
			continue
		}
		stats.Records++
		if record.Reciprocal {
			stats.Reciprocal++
		}
	}
	if stats.Records > 0 {
		stats.Sources = 1
	}
	return stats
}

// similarityNarrows reports whether raw lists built under from still hold
// every list under to: a threshold no lower and a top-K no larger (margin and
// the reciprocal requirement act on the published lists only).
func similarityNarrows(from, to SimilarityPolicy) bool {
	return to.Threshold >= from.Threshold && to.TopK <= from.TopK
}

// similarityNarrowRaw keeps each list's entries at or above to's threshold,
// at most to's top-K: exactly the lists a build under to would score.
func similarityNarrowRaw(raw map[int64][]similarityCandidate, to SimilarityPolicy) map[int64][]similarityCandidate {
	out := make(map[int64][]similarityCandidate, len(raw))
	for source, list := range raw {
		kept := make([]similarityCandidate, 0, min(len(list), max(to.TopK, 0)))
		for _, c := range list {
			if len(kept) < to.TopK && similarityScanAdmits(c.score, to) {
				kept = append(kept, c)
			}
		}
		if len(kept) > 0 {
			out[source] = kept
		}
	}
	return out
}

// vectorFingerprint identifies one vector's exact bits, for the saved copy's
// diff at load (similarity_persist.go). Within a process identity is the
// pointer (similarity_maintain.go); this is only for a restart.
func similarityVectorFingerprint(vector []float32) uint64 {
	h := uint64(len(vector))*0x9E3779B97F4A7C15 ^ 0xD6E8FEB86659FD93
	for _, value := range vector {
		h ^= uint64(math.Float32bits(value)) * 0xBF58476D1CE4E5B9
		h = bits.RotateLeft64(h, 27) * 0x94D049BB133111EB
	}
	return h ^ (h >> 31)
}
