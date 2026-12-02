package palace

// recall_corpus_derive.go — Gormlin-native. The next Generation's recall
// corpus derived from the one retained for an earlier Generation of the same
// database and selection (gormlin_bugs:580; jeff:228 "I would like the
// palace to be fixed, not left half-assed").
//
// Before this file the first recall or whiff after ANY write rebuilt the whole
// corpus: every memory's anchors parsed (regexes) and every field tokenized,
// ~6.9 s at 30,000 memories. A published engine is immutable and a mutation
// shares every memory and edge it does not change (engine_published.go), so
// the delta between two engines is exactly the memories whose *Memory differs
// and, when any edge row differs, the claims. The derivation:
//   - same engine (a checkpoint republishes it): the corpus as it was, its
//     coverage restamped with the new Generation (reused);
//   - memories by pointer, edges by pointer; the claims and the authority
//     exclusion are recomputed only when an edge row changed, and every memory
//     whose exclusion flipped joins the delta;
//   - no memory changed and no edge changed: reused, as above;
//   - otherwise each changed memory leaves or joins the pool or replaces its
//     value, and only those whose indexed text (subject, content, keywords,
//     tags) or pool membership changed touch the statistics and anchors
//     (recall_field_stats_derived.go, recall_anchor_index_derived.go): an
//     embed re-indexes nothing. Coverage is recomputed for the new View.
//
// The result answers exactly as a full rebuild would. It is refused, and the
// caller rebuilds and logs why, when the delta is unknown (a View or corpus
// without an engine to compare), or when it passes the delta limit: more
// changed memories in one step, or more documents overlaid since the last
// full build, than max(64, memories/8). A derivation copies the overlay and
// every lexical lookup of an overlaid document consults it, so past an eighth
// of the database the copies and lookups stop being small next to a rebuild,
// while a rebuild every memories/8 text changes amortizes to about eight
// memories' build work per change. The 64 floor keeps a small database
// deriving: its rebuild costs milliseconds either way.

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	recallCorpusDeltaFloor    = 64
	recallCorpusDeltaFraction = 8
)

// recallCorpusDelta is one derivation attempt: a corpus and how it was
// obtained (reused or derived), or the cause a rebuild must name.
type recallCorpusDelta struct {
	corpus           *recallCorpus
	source, cause    string
	changed, indexed int // memories in the delta; of them, re-indexed
	limit, overlay   int
	claimsRebuilt    bool
	diff, claims     time.Duration
	apply, coverage  time.Duration
}

func (s *RecallService) recallDeltaLimit(memories int) int {
	floor := recallCorpusDeltaFloor
	if s.deltaFloor > 0 {
		floor = s.deltaFloor
	}
	return max(floor, memories/recallCorpusDeltaFraction)
}

// deriveRecallCorpus derives view's corpus from prev, or returns the cause a
// rebuild must name. prev is only read.
func (s *RecallService) deriveRecallCorpus(ctx context.Context, prev *recallCorpus, view View, normalized recallNormalized,
	profile seam.PalaceEmbeddingProfile, log *slog.Logger) (recallCorpusDelta, error) {
	out := recallCorpusDelta{limit: s.recallDeltaLimit(prev.scanned), overlay: prev.stats.overlaid()}
	snap := viewEngine(view)
	if snap == nil || prev.source == nil {
		out.cause = "delta_unknown"
		return out, nil
	}
	if snap == prev.source {
		out.corpus, out.source = prev.restamped(view, snap), corpusSourceReused
		return out, nil
	}
	started := time.Now()
	ids, within := changedMemoryIDs(prev.source.Memories, snap.Memories, out.limit)
	out.changed, out.diff = len(ids), time.Since(started)
	if !within {
		out.cause = "delta_too_large"
		return out, nil
	}
	authority, graph, excluded := prev.authorityClaims, prev.graphClaims, prev.excludedSet
	if !sameEdgeRows(prev.source.OutEdges, snap.OutEdges) {
		started = time.Now()
		var skipped int
		var err error
		if authority, graph, skipped, err = GraphAndAuthorityClaims(ctx, view.Database(), view); err != nil {
			return out, err
		}
		if skipped > 0 {
			log.Warn("recall_claims", "skipped", skipped, "cause", "edge_lift_refused")
		}
		if excluded, err = s.excludedIDs(ctx, view.Database(), normalized.Intent, authority, log); err != nil {
			return out, err
		}
		ids = mergeIDs(ids, exclusionFlipped(prev.excludedSet, excluded))
		out.claimsRebuilt, out.claims, out.changed = true, time.Since(started), len(ids)
	}
	if len(ids) == 0 && !out.claimsRebuilt {
		out.corpus, out.source = prev.restamped(view, snap), corpusSourceReused
		return out, nil
	}
	started = time.Now()
	pool, poolSize := maps.Clone(prev.pool), prev.poolSize
	var changes []recallDocChange
	for _, id := range ids {
		old, was := prev.pool[id]
		cur, exists := view.Memory(id)
		_, hidden := excluded[id]
		now := exists && !hidden && recallPoolMatches(cur, normalized.Filter)
		if was {
			delete(pool, id)
			poolSize = poolSize.plus(old, -1)
		}
		if now {
			pool[id] = cur
			poolSize = poolSize.plus(cur, 1)
		}
		if was == now && (!was || sameIndexedText(old, cur)) {
			continue
		}
		change := recallDocChange{id: id}
		if was {
			change.old = &old
		}
		if now {
			change.new = &cur
		}
		changes = append(changes, change)
	}
	out.indexed = len(changes)
	if out.overlay+len(changes) > out.limit {
		out.cause, out.overlay = "overlay_limit", out.overlay+len(changes)
		return out, nil
	}
	stats, anchors := deriveFieldStats(prev.stats, changes), deriveAnchorIndex(prev.anchors, changes)
	if stats == nil || anchors == nil {
		out.cause = "delta_unknown"
		return out, nil
	}
	poolSize.owned += goMapBytes(len(pool), 8, memoryValueBytes) - goMapBytes(len(prev.pool), 8, memoryValueBytes)
	corpus := &recallCorpus{authorityClaims: authority, graphClaims: graph, pool: pool, scanned: view.MemoryCount(),
		excluded: countExcluded(view, excluded, normalized.Filter), stats: stats, anchors: anchors,
		source: snap, excludedSet: excluded, poolSize: poolSize, baseBytes: prev.baseBytes}
	out.overlay, out.apply = stats.overlaid(), time.Since(started)
	started = time.Now()
	var err error
	corpus.coverage, err = s.recallCoverage(ctx, recallLocal{view: view, pool: pool}, recallCohort(profile), profile,
		seam.PalaceArchive(normalized.Filter.Archive))
	if err != nil {
		return out, err
	}
	out.coverage = time.Since(started)
	corpus.size = poolSize
	corpus.size.owned += corpus.baseBytes + recallClaimsBytes(corpus) + stats.overlayBytes() + anchors.overlayBytes()
	corpus.sized = true
	out.corpus, out.source = corpus, corpusSourceDerived
	return out, nil
}

// restamped is c for view's Generation when nothing it was built from
// changed: everything shared, the coverage carrying the new Generation.
func (c *recallCorpus) restamped(view View, snap *snapshotData) *recallCorpus {
	next := *c
	next.source = snap
	gen := view.Generation()
	next.coverage.Generation.Sequence, next.coverage.Generation.Digest = gen.Sequence, gen.Digest
	if c.coverage.Projection != nil {
		receipt := *c.coverage.Projection
		receipt.Generation.Sequence, receipt.Generation.Digest, receipt.Generation.GraphRevision = gen.Sequence, gen.Digest, gen.GraphRevision
		next.coverage.Projection = &receipt
	}
	return &next
}

// viewEngine is the published engine a Store View reads, or nil for any
// other View (nothing to compare against).
func viewEngine(view View) *snapshotData {
	v, ok := view.(*storeView)
	if !ok {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.released {
		return nil
	}
	return v.snap
}

// changedMemoryIDs is every memory ID whose stored record differs between two
// published engines, ascending, or false once more than limit differ.
func changedMemoryIDs(old, cur map[int64]*Memory, limit int) ([]int64, bool) {
	var ids []int64
	for id, memory := range cur {
		if old[id] != memory {
			if ids = append(ids, id); len(ids) > limit {
				return ids, false
			}
		}
	}
	for id := range old {
		if _, kept := cur[id]; !kept {
			if ids = append(ids, id); len(ids) > limit {
				return ids, false
			}
		}
	}
	slices.Sort(ids)
	return ids, true
}

// sameEdgeRows reports whether two engines hold the very same edge rows.
func sameEdgeRows(old, cur map[int64][]*Edge) bool {
	if len(old) != len(cur) {
		return false
	}
	for id, edges := range cur {
		if previous, ok := old[id]; !ok || !slices.Equal(previous, edges) {
			return false
		}
	}
	return true
}

func exclusionFlipped(old, cur map[int64]struct{}) []int64 {
	var ids []int64
	for id := range old {
		if _, still := cur[id]; !still {
			ids = append(ids, id)
		}
	}
	for id := range cur {
		if _, was := old[id]; !was {
			ids = append(ids, id)
		}
	}
	return ids
}

func mergeIDs(a, b []int64) []int64 {
	out := append(slices.Clone(a), b...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return slices.Compact(out)
}

// countExcluded is the full build's excluded count: memories the filter keeps
// that the exclusion removes.
func countExcluded(view View, excluded map[int64]struct{}, filter RecallPoolFilter) int {
	n := 0
	for id := range excluded {
		if memory, ok := view.Memory(id); ok && recallPoolMatches(memory, filter) {
			n++
		}
	}
	return n
}

// sameIndexedText reports whether two versions of a memory index the same:
// the statistics and the anchors read only these fields.
func sameIndexedText(a, b Memory) bool {
	return a.Subject == b.Subject && a.Content == b.Content && slices.Equal(a.Keywords, b.Keywords) && slices.Equal(a.Tags, b.Tags)
}
