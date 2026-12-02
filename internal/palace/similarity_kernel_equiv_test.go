package palace

// similarity_kernel_equiv_test.go — the exactness proof for the parallel
// build (similarity_kernel.go) and the row-by-row update
// (similarity_delta.go): on random vectors, with ties, margins and the
// reciprocal requirement, both produce the lists the one-source-at-a-time
// all-pairs build produces (corpus.shape per source, then reciprocal marking):
// same targets, ranks, reciprocal flags, and bit-identical scores and margins.

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"testing"
)

// similarityBuildInMemory is the reference: the all-pairs build as it ran
// before the kernel, one source at a time through corpus.shape.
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
	stats, entries := similarityMarkReciprocal(lists, policy)
	return &similarityBuilt{neighbors: lists, stats: stats, entries: entries}, nil
}

// equivCorpus builds a corpus from id -> vector, as newSimilarityCorpus would.
func equivCorpus(t *testing.T, vectors map[int64][]float32) *similarityCorpus {
	t.Helper()
	c := &similarityCorpus{index: map[int64]int{}, excludedIDs: map[int64]bool{}}
	for id := range vectors {
		c.ids = append(c.ids, id)
	}
	sort.Slice(c.ids, func(i, j int) bool { return c.ids[i] < c.ids[j] })
	for i, id := range c.ids {
		norm, err := similarityScanNorm(context.Background(), vectors[id])
		if err != nil || norm == 0 {
			t.Fatalf("vector %d unusable", id)
		}
		c.index[id] = i
		c.vectors = append(c.vectors, vectors[id])
		c.norms = append(c.norms, norm)
	}
	return c
}

func equivVectors(rng *rand.Rand, n, dims, clusters int, firstID int64) map[int64][]float32 {
	centers := make([][]float64, clusters)
	for c := range centers {
		centers[c] = make([]float64, dims)
		for k := range centers[c] {
			centers[c][k] = rng.NormFloat64()
		}
	}
	out := map[int64][]float32{}
	for i := 0; i < n; i++ {
		id := firstID + int64(i)*3
		if i > 0 && rng.Intn(9) == 0 { // an exact duplicate: equal scores, ties broken by id
			out[id] = append([]float32(nil), out[id-3]...)
			continue
		}
		center := centers[rng.Intn(clusters)]
		v := make([]float32, dims)
		for k := range v {
			v[k] = float32(center[k] + 0.6*rng.NormFloat64())
		}
		out[id] = v
	}
	return out
}

func equivCompare(t *testing.T, label string, got, want map[int64][]SimilarityRecord) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d lists, want %d", label, len(got), len(want))
	}
	for source, records := range want {
		have := got[source]
		if len(have) != len(records) {
			t.Fatalf("%s: source %d has %d records, want %d", label, source, len(have), len(records))
		}
		for k, r := range records {
			h := have[k]
			if h.Target != r.Target || h.Rank != r.Rank || h.Reciprocal != r.Reciprocal ||
				math.Float64bits(h.Score) != math.Float64bits(r.Score) || math.Float64bits(h.Margin) != math.Float64bits(r.Margin) {
				t.Fatalf("%s: source %d record %d = %+v, want %+v", label, source, k, h, r)
			}
		}
	}
}

var equivPolicies = []SimilarityPolicy{
	{Threshold: 0.65, TopK: 10},
	{Threshold: 0.2, TopK: 5, Margin: 0.01},
	{Threshold: -1, TopK: 25, RequireReciprocal: true},
	{Threshold: 0.5, TopK: 1},
	{Threshold: 0.3, TopK: 7, Margin: 0.003, RequireReciprocal: true},
}

// The parallel kernel equals the one-source-at-a-time build.
func TestSimilarityKernelEqualsAllPairs(t *testing.T) {
	ctx := context.Background()
	rng := rand.New(rand.NewSource(20261202))
	for _, size := range []struct{ n, dims, clusters int }{{1, 4, 1}, {2, 3, 1}, {5, 3, 2}, {37, 17, 3}, {301, 64, 6}, {1500, 96, 20}} {
		corpus := equivCorpus(t, equivVectors(rng, size.n, size.dims, size.clusters, 11))
		for p, policy := range equivPolicies {
			want, err := similarityBuildInMemory(ctx, corpus, policy)
			if err != nil {
				t.Fatal(err)
			}
			for _, workers := range []int{1, 3, 8} {
				lists, err := similarityAllPairs(ctx, corpus, policy, workers, &similarityProgress{})
				if err != nil {
					t.Fatal(err)
				}
				got := similarityBuiltFromRaw(corpus, similarityRawByID(corpus, lists), policy)
				label := fmt.Sprintf("n=%d dims=%d policy=%d workers=%d", size.n, size.dims, p, workers)
				equivCompare(t, label, got.neighbors, want.neighbors)
				if got.stats != want.stats || got.entries != want.entries {
					t.Fatalf("%s: stats %+v/%d, want %+v/%d", label, got.stats, got.entries, want.stats, want.entries)
				}
			}
		}
	}
}

// Row-by-row updates (vector edits, removals, additions, a batch) equal a
// fresh all-pairs build of the changed corpus, step after step.
func TestSimilarityDeltaEqualsAllPairs(t *testing.T) {
	ctx := context.Background()
	rescans, merges := 0, 0
	defer func() {
		if rescans == 0 || merges == 0 {
			t.Errorf("the updates never exercised both paths: %d rescanned rows, %d merged lists", rescans, merges)
		}
	}()
	for p, policy := range equivPolicies {
		rng := rand.New(rand.NewSource(int64(7 + p)))
		vectors := equivVectors(rng, 400, 24, 8, 5)
		corpus := equivCorpus(t, vectors)
		lists, err := similarityAllPairs(ctx, corpus, policy, 4, nil)
		if err != nil {
			t.Fatal(err)
		}
		state := similarityBuiltFromRaw(corpus, similarityRawByID(corpus, lists), policy)
		nextID := int64(5000)
		for step := 0; step < 40; step++ {
			changed := map[int64]bool{}
			for k := 0; k <= step%4; k++ {
				ids := equivIDs(vectors)
				switch op := rng.Intn(4); {
				case op == 0 && len(ids) > 2: // remove
					id := ids[rng.Intn(len(ids))]
					delete(vectors, id)
					changed[id] = true
				case op == 1: // add, sometimes a duplicate of an existing vector
					src := vectors[ids[rng.Intn(len(ids))]]
					v := append([]float32(nil), src...)
					if rng.Intn(2) == 0 {
						v[rng.Intn(len(v))] += float32(rng.NormFloat64())
					}
					vectors[nextID], changed[nextID] = v, true
					nextID++
				default: // edit: move toward another memory
					id, other := ids[rng.Intn(len(ids))], ids[rng.Intn(len(ids))]
					v := append([]float32(nil), vectors[other]...)
					v[rng.Intn(len(v))] += float32(0.3 * rng.NormFloat64())
					vectors[id], changed[id] = v, true
				}
			}
			next := equivCorpus(t, vectors)
			ids := make([]int64, 0, len(changed))
			for id := range changed {
				ids = append(ids, id)
			}
			sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
			got, receipt, err := similarityApplyDelta(ctx, state, len(state.corpus.ids), next, ids, policy)
			if err != nil {
				t.Fatalf("policy %d step %d: delta failed: %v", p, step, err)
			}
			if receipt.fallback != "" {
				// Threshold -1 admits every pair: removing one memory empties a
				// slot in every full list, which is a bulk change by design.
				if policy.Threshold >= 0 {
					t.Fatalf("policy %d step %d: unexpected %q (%d changed)", p, step, receipt.fallback, len(ids))
				}
				lists, err := similarityAllPairs(ctx, next, policy, 4, nil)
				if err != nil {
					t.Fatal(err)
				}
				state = similarityBuiltFromRaw(next, similarityRawByID(next, lists), policy)
				continue
			}
			want, err := similarityBuildInMemory(ctx, next, policy)
			if err != nil {
				t.Fatal(err)
			}
			rescans += receipt.rowsRescanned
			merges += receipt.listsChanged - receipt.rowsScored - receipt.rowsRescanned
			label := fmt.Sprintf("policy %d step %d (%d changed, %d rescanned)", p, step, len(ids), receipt.rowsRescanned)
			equivCompare(t, label, got.neighbors, want.neighbors)
			full := similarityBuiltFromRaw(next, got.raw, policy)
			if got.stats != want.stats || got.entries != want.entries || got.approxBytes != full.approxBytes {
				t.Fatalf("%s: stats %+v/%d/%d, want %+v/%d/%d", label, got.stats, got.entries, got.approxBytes, want.stats, want.entries, full.approxBytes)
			}
			state = got
		}
	}
}

func equivIDs(vectors map[int64][]float32) []int64 {
	ids := make([]int64, 0, len(vectors))
	for id := range vectors {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
