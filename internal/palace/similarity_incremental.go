package palace

// similarity_incremental.go — Gormlin-native. Option C (Jeff 2026-12-01 12:45
// PT): keep the similarity PROJECTION (no stored similarity rows) and keep it
// current per write, so a read right after a write needs no O(n^2) rebuild.
//
// The update is a diff against the projection's own state, not an event
// replay: the eligible cohort of the new View is fingerprinted and compared
// with the fingerprints the published state was built from. A memory that
// appeared, vanished (deleted, archived, superseded, vector cleared by an edit)
// or whose vector bytes changed is "changed". Only lists that a changed memory
// was in, or that its new score can enter, are rescanned — with the same
// corpus.shape a full rebuild uses — so the result is the state a full rebuild
// of the same Generation would publish. A write that no announcement reached is
// still caught by the next diff; nothing is lost by a missed signal.

import (
	"context"
	"sort"
	"time"
)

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

// similarityBuildInMemory is the full rebuild over one corpus.
func similarityBuildInMemory(ctx context.Context, corpus *similarityCorpus, policy SimilarityPolicy) (*similarityBuilt, error) {
	lists := make(map[int64][]SimilarityRecord)
	for i, id := range corpus.ids {
		records, err := corpus.shape(ctx, i, policy)
		if err != nil {
			return nil, err
		}
		if len(records) > 0 {
			lists[id] = records
		}
	}
	return similarityFinishInMemory(lists, corpus, policy), nil
}

func similarityFinishInMemory(lists map[int64][]SimilarityRecord, corpus *similarityCorpus, policy SimilarityPolicy) *similarityBuilt {
	stats, entries := similarityMarkReciprocal(lists, policy)
	bytes := int64(0)
	for _, records := range lists {
		bytes += int64(cap(records))*similarityBytesPerRecord + similaritySourceOverheadBytes
	}
	bytes += int64(len(corpus.ids)) * 16
	return &similarityBuilt{policy: policy, state: ProjectionReady, neighbors: lists, archived: map[int64]bool{},
		entries: entries, approxBytes: bytes, stats: stats, fingerprints: corpus.fingerprints()}
}

// similarityUpdateReceipt is what one incremental update did, for its INFO
// receipt and the tests.
type similarityUpdateReceipt struct {
	changed, pendingVector, affected, added, removed int
	memories                                         []int64
	fallback                                         string
}

// similarityIncremental computes the next state from prior against view. A
// non-empty receipt.fallback names why a full rebuild must run instead.
func similarityIncremental(ctx context.Context, view View, cohort VectorCohort, policy SimilarityPolicy, prior *similarityBuilt) (*similarityBuilt, similarityUpdateReceipt, error) {
	var receipt similarityUpdateReceipt
	if policy.Margin > 0 {
		// Margin admission depends on the trimmed tail of each candidate list,
		// which the published lists no longer hold; only a rescan of every list
		// is exact.
		receipt.fallback = "margin_policy_nonzero"
		return nil, receipt, nil
	}
	corpus, err := newSimilarityCorpus(ctx, view, cohort, false)
	if err != nil {
		return nil, receipt, err
	}
	next := corpus.fingerprints()
	changed := make(map[int64]bool)
	for id, fp := range next {
		if old, ok := prior.fingerprints[id]; !ok || old != fp {
			changed[id] = true
		}
	}
	for id := range prior.fingerprints {
		if _, ok := next[id]; !ok {
			changed[id] = true
			if memory, exists := view.Memory(id); exists && !memory.IsArchived && !corpus.excludedIDs[id] {
				receipt.pendingVector++ // live, not excluded by archive: its vector is missing or unusable
			}
		}
	}
	receipt.changed = len(changed)
	if len(changed) > 32 && len(changed) > len(corpus.ids)/4 {
		receipt.fallback = "bulk_change"
		return nil, receipt, nil
	}
	for id := range changed {
		receipt.memories = append(receipt.memories, id)
	}
	sort.Slice(receipt.memories, func(i, j int) bool { return receipt.memories[i] < receipt.memories[j] })

	affected := make(map[int64]bool)
	for source, records := range prior.neighbors {
		if changed[source] {
			affected[source] = true
			continue
		}
		for _, record := range records {
			if changed[record.Target] {
				affected[source] = true
				break
			}
		}
	}
	for id := range changed {
		i, ok := corpus.index[id]
		if !ok {
			continue
		}
		affected[id] = true
		for j, target := range corpus.ids {
			if j == i || changed[target] || affected[target] {
				continue
			}
			score := corpus.score(i, j)
			if !similarityScanAdmits(score, policy) {
				continue
			}
			old := prior.neighbors[target]
			if len(old) < policy.TopK || score >= old[len(old)-1].Score {
				affected[target] = true
			}
		}
	}
	receipt.affected = len(affected)

	lists := make(map[int64][]SimilarityRecord, len(prior.neighbors)+len(changed))
	for source, records := range prior.neighbors {
		if affected[source] {
			continue
		}
		lists[source] = append([]SimilarityRecord(nil), records...)
	}
	for source := range affected {
		before := prior.neighbors[source]
		var after []SimilarityRecord
		if i, ok := corpus.index[source]; ok {
			if after, err = corpus.shape(ctx, i, policy); err != nil {
				return nil, receipt, err
			}
		}
		if len(after) > 0 {
			lists[source] = after
		}
		added, removed := similarityListDelta(before, after)
		receipt.added += added
		receipt.removed += removed
	}
	return similarityFinishInMemory(lists, corpus, policy), receipt, nil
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

// similarityRebuildCause names why a full rebuild ran, for its receipt.
func similarityRebuildCause(reuse bool, prior *similarityBuilt, fallback string) string {
	switch {
	case fallback != "":
		return fallback
	case !reuse:
		return "rebuild_requested"
	case prior == nil:
		return "not_built_or_inputs_changed"
	default:
		return "file_backed_state"
	}
}

func similarityFirstIDs(ids []int64, limit int) []int64 {
	if len(ids) > limit {
		return ids[:limit]
	}
	return ids
}

func similarityElapsedMS(started time.Time) int64 { return time.Since(started).Milliseconds() }
