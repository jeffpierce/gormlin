package palace

// similarity_delta.go — Gormlin-native. The incremental update of a
// maintained state for a set of changed memories, exact by construction:
//
//   - a changed memory that is eligible is scored as one whole row (O(n));
//   - any other source r keeps its raw list minus the changed targets, merged
//     with the changed rows' scores against r. That is exact unless r's list
//     was full and lost entries no new score better than its old K-th entry
//     replaces: then something outside the old list may now belong, and r is
//     rescanned as one row. Every unchanged candidate outside a full list
//     ranks below that list's K-th entry, which is what makes the rest exact;
//   - published lists, reciprocal flags and stats change only for sources whose
//     raw list changed and the sources those lists (old or new) name.
//
// More rows than similarityIncrementalMaxRows is a bulk change: a full build
// off the caller's path is cheaper than scoring that many rows here.

import (
	"context"
	"slices"
)

// similarityIncrementalMaxRows bounds the rows one incremental update scores.
func similarityIncrementalMaxRows(sources int) int { return max(64, sources/64) }

type similarityDeltaReceipt struct {
	changed, rowsScored, rowsRescanned, listsChanged, flagRows, added, removed int
	memories                                                                   []int64
	fallback                                                                   string
}

// similarityApplyDelta returns the state for next, given prior's raw lists and
// the changed ids. A non-empty receipt.fallback means a full build must run.
func similarityApplyDelta(ctx context.Context, prior *similarityBuilt, priorSources int, next *similarityCorpus, changed []int64, policy SimilarityPolicy) (*similarityBuilt, similarityDeltaReceipt, error) {
	receipt := similarityDeltaReceipt{changed: len(changed), memories: similarityFirstIDs(changed, 16)}
	limit := similarityIncrementalMaxRows(len(next.ids))
	isChanged := make(map[int64]bool, len(changed))
	var rows []int
	for _, id := range changed {
		isChanged[id] = true
		if i, ok := next.index[id]; ok {
			rows = append(rows, i)
		}
	}
	if len(rows) > limit {
		receipt.fallback = "bulk_change"
		return nil, receipt, nil
	}
	workers := similarityBuildWorkers(len(next.ids))
	scored, err := next.scoreRows(ctx, rows, policy, true, workers)
	if err != nil {
		return nil, receipt, err
	}
	raw := make(map[int64][]similarityCandidate, len(prior.raw)+len(rows))
	for source, list := range prior.raw {
		if !isChanged[source] {
			raw[source] = list
		}
	}
	touched := make(map[int64]bool)
	for _, id := range changed {
		if len(prior.raw[id]) > 0 {
			touched[id] = true
		}
	}
	inserts := make(map[int64][]similarityCandidate)
	for q, i := range rows {
		source := next.ids[i]
		touched[source] = true
		if len(scored[q].top) > 0 {
			raw[source] = scored[q].top
		}
		for _, c := range scored[q].admitted {
			if !isChanged[c.target] {
				inserts[c.target] = append(inserts[c.target], similarityCandidate{target: source, score: c.score})
			}
		}
	}
	candidates := make(map[int64]bool, len(inserts))
	for target := range inserts {
		candidates[target] = true
	}
	for source, list := range prior.raw {
		if isChanged[source] {
			continue
		}
		for _, c := range list {
			if isChanged[c.target] {
				candidates[source] = true
				break
			}
		}
	}
	var rescan []int
	for source := range candidates {
		old := prior.raw[source]
		kept := make([]similarityCandidate, 0, max(len(old), policy.TopK))
		for _, c := range old {
			if !isChanged[c.target] {
				kept = append(kept, c)
			}
		}
		ins := inserts[source]
		if len(old) == policy.TopK && len(kept) < policy.TopK {
			better := 0
			for _, c := range ins {
				if similarityOutranks(c, old[len(old)-1]) {
					better++
				}
			}
			if len(kept)+better < policy.TopK {
				rescan = append(rescan, next.index[source])
				continue
			}
		}
		for _, c := range ins {
			kept = similarityInsertTopK(kept, c, policy.TopK)
		}
		if !slices.Equal(kept, old) {
			touched[source] = true
			if len(kept) > 0 {
				raw[source] = kept
			} else {
				delete(raw, source)
			}
		}
	}
	if len(rows)+len(rescan) > limit {
		receipt.fallback = "bulk_change"
		return nil, receipt, nil
	}
	rescanned, err := next.scoreRows(ctx, rescan, policy, false, workers)
	if err != nil {
		return nil, receipt, err
	}
	for q, i := range rescan {
		source := next.ids[i]
		touched[source] = true
		if len(rescanned[q].top) > 0 {
			raw[source] = rescanned[q].top
		} else {
			delete(raw, source)
		}
	}
	receipt.rowsScored, receipt.rowsRescanned, receipt.listsChanged = len(rows), len(rescan), len(touched)
	built := similarityRepublish(prior, raw, touched, policy, &receipt)
	built.corpus = next
	built.approxBytes += int64(len(next.ids)-priorSources) * 16
	return built, receipt, memoryContext(ctx)
}

// similarityRepublish derives the published lists of the touched sources and
// re-marks reciprocal flags on every source whose flags can have moved:
// a record r->t changes only when t's list changed and r is in t's old or new
// list. Stats are adjusted by those sources' old and new shares.
func similarityRepublish(prior *similarityBuilt, raw map[int64][]similarityCandidate, touched map[int64]bool, policy SimilarityPolicy, receipt *similarityDeltaReceipt) *similarityBuilt {
	lists := make(map[int64][]SimilarityRecord, len(prior.neighbors)+len(touched))
	for source, records := range prior.neighbors {
		lists[source] = records
	}
	flagRows := make(map[int64]bool, len(touched)*(policy.TopK+1))
	for source := range touched {
		flagRows[source] = true
		for _, r := range prior.neighbors[source] {
			flagRows[r.Target] = true
		}
		if records := similarityShapeRaw(raw[source], policy); len(records) > 0 {
			lists[source] = records
		} else {
			delete(lists, source)
		}
		for _, r := range lists[source] {
			flagRows[r.Target] = true
		}
		added, removed := similarityListDelta(prior.neighbors[source], lists[source])
		receipt.added += added
		receipt.removed += removed
	}
	stats, bytes := prior.stats, prior.approxBytes
	for source := range flagRows {
		old := prior.neighbors[source]
		records := lists[source]
		fresh := touched[source]
		for k := range records {
			want := false
			for _, back := range lists[records[k].Target] {
				if back.Target == source {
					want = true
					break
				}
			}
			if records[k].Reciprocal != want {
				if !fresh {
					records = append(make([]SimilarityRecord, 0, cap(records)), records...)
					lists[source], fresh = records, true
				}
				records[k].Reciprocal = want
			}
		}
		before, after := similarityListStats(old, policy), similarityListStats(lists[source], policy)
		stats.Sources += after.Sources - before.Sources
		stats.Records += after.Records - before.Records
		stats.Reciprocal += after.Reciprocal - before.Reciprocal
		bytes += similarityListBytes(lists[source]) - similarityListBytes(old)
	}
	receipt.flagRows = len(flagRows)
	return &similarityBuilt{policy: policy, state: ProjectionReady, neighbors: lists, raw: raw, archived: map[int64]bool{},
		entries: stats.Records, approxBytes: bytes, stats: stats}
}
