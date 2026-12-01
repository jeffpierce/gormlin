package palace

// similarity_corpus.go — Gormlin-native. The one scoring corpus the in-memory
// similarity state is built from: the full rebuild, the per-write incremental
// update and the explicit exploration read all score through it, so a full
// rebuild of a Generation produces exactly the state the incremental path
// maintained (projection.go's rule for incremental maintenance).
//
// Eligibility is decided HERE, before any score is ranked (Jeff 2026-12-01
// 12:53 PT: "The search itself should ignore memories with an archived
// flag"): an archived memory, a memory an active exclusionary claim
// (supersedes, duplicate_of) points at, a memory with no vector in the cohort
// and a zero-norm vector never enter the candidate set, so they can neither
// hold a neighbor list nor take a top-K slot in anyone else's.

import (
	"context"
	"hash/fnv"
	"math"
	"sort"
)

type similarityCorpus struct {
	ids     []int64
	index   map[int64]int
	vectors [][]float32 // borrowed from the held View; never retained past it
	norms   []float64
	// excludedIDs are the authority-excluded memories of this View.
	excludedIDs map[int64]bool
	// skipped counts, for the receipt
	archived, excluded, unusable int
}

// similarityAuthorityExcluded is the authority exclusion rule
// (authority_exclusion.go) applied to the View's stored rows: the target of an
// active exclusionary semantic claim leaves the candidate pool.
func similarityAuthorityExcluded(ctx context.Context, view View) (map[int64]bool, error) {
	excluded := make(map[int64]bool)
	err := view.EachEdge(ctx, func(edge Edge) bool {
		if edge.Class != EdgeClassSemantic {
			return true
		}
		definition, err := LookupRelationType(edge.RelationType)
		if err == nil && definition.Status == RelationStatusActive &&
			definition.Classification == RelationClassificationExclusionary {
			excluded[edge.TargetID] = true
		}
		return true
	})
	return excluded, err
}

// newSimilarityCorpus gathers the eligible cohort vectors of one held View.
// includeInactive admits archived and authority-excluded memories; only the
// explicit exploration read (include_archived) asks for that.
func newSimilarityCorpus(ctx context.Context, view View, cohort VectorCohort, includeInactive bool) (*similarityCorpus, error) {
	var excluded map[int64]bool
	if !includeInactive {
		var err error
		if excluded, err = similarityAuthorityExcluded(ctx, view); err != nil {
			return nil, err
		}
	}
	c := &similarityCorpus{index: make(map[int64]int), excludedIDs: excluded}
	dimensions := 0
	var scanErr error
	err := view.EachVector(ctx, cohort, func(id int64, vector []float32, archived bool) bool {
		if !includeInactive && archived {
			c.archived++
			return true
		}
		if excluded[id] {
			c.excluded++
			return true
		}
		if dimensions == 0 {
			dimensions = len(vector)
		}
		norm, err := similarityScanNorm(ctx, vector)
		if err != nil {
			scanErr = err
			return false
		}
		if len(vector) != dimensions || norm == 0 {
			c.unusable++
			return true
		}
		c.index[id] = len(c.ids)
		c.ids = append(c.ids, id)
		c.vectors = append(c.vectors, vector)
		c.norms = append(c.norms, norm)
		return true
	})
	if err != nil {
		return nil, err
	}
	if scanErr != nil {
		return nil, scanErr
	}
	if !sort.SliceIsSorted(c.ids, func(i, j int) bool { return c.ids[i] < c.ids[j] }) {
		order := make([]int, len(c.ids))
		for i := range order {
			order[i] = i
		}
		sort.Slice(order, func(i, j int) bool { return c.ids[order[i]] < c.ids[order[j]] })
		ids, vectors, norms := make([]int64, len(order)), make([][]float32, len(order)), make([]float64, len(order))
		for at, from := range order {
			ids[at], vectors[at], norms[at] = c.ids[from], c.vectors[from], c.norms[from]
			c.index[ids[at]] = at
		}
		c.ids, c.vectors, c.norms = ids, vectors, norms
	}
	return c, memoryContext(ctx)
}

// score is cosine over the precomputed norms. Summation order matches
// similarityScanCosine, and the expression is symmetric, so score(i,j) and
// score(j,i) are bit-identical.
func (c *similarityCorpus) score(i, j int) float64 {
	a, b := c.vectors[i], c.vectors[j]
	var dot float64
	for k := range a {
		dot += float64(a[k]) * float64(b[k])
	}
	return dot / (c.norms[i] * c.norms[j])
}

// shape is one source's top-K list under policy: threshold admission, score
// descending with ties to the lower id, the TopK cap, margin admission and
// ranks from 1. Reciprocal flags are the caller's whole-state pass.
func (c *similarityCorpus) shape(ctx context.Context, i int, policy SimilarityPolicy) ([]SimilarityRecord, error) {
	if policy.TopK <= 0 {
		return nil, nil
	}
	candidates := make([]SimilarityRecord, 0, policy.TopK)
	for j, id := range c.ids {
		if j == i {
			continue
		}
		if j%256 == 0 {
			if err := memoryContext(ctx); err != nil {
				return nil, err
			}
		}
		score := c.score(i, j)
		if !similarityScanAdmits(score, policy) {
			continue
		}
		at := 0
		for at < len(candidates) && (candidates[at].Score > score ||
			(candidates[at].Score == score && candidates[at].Target < id)) {
			at++
		}
		if at >= policy.TopK {
			continue
		}
		if len(candidates) < policy.TopK {
			candidates = append(candidates, SimilarityRecord{})
		}
		copy(candidates[at+1:], candidates[at:len(candidates)-1])
		candidates[at] = SimilarityRecord{Target: id, Score: score}
	}
	records := ApplySimilarityMarginPolicy(candidates, policy)
	for k := range records {
		records[k].Rank = k + 1
	}
	return records, nil
}

// fingerprints identifies each eligible memory's exact vector bytes, so an
// incremental update finds what changed by diff rather than by trusting that
// every write path announced itself.
func (c *similarityCorpus) fingerprints() map[int64]uint64 {
	out := make(map[int64]uint64, len(c.ids))
	var raw [4]byte
	for i, id := range c.ids {
		h := fnv.New64a()
		for _, value := range c.vectors[i] {
			bits := math.Float32bits(value)
			raw[0], raw[1], raw[2], raw[3] = byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24)
			_, _ = h.Write(raw[:])
		}
		out[id] = h.Sum64()
	}
	return out
}

// similarityMarkReciprocal recomputes every Reciprocal flag from scratch over
// complete, pre-reciprocal lists, and returns stats honoring RequireReciprocal.
func similarityMarkReciprocal(lists map[int64][]SimilarityRecord, policy SimilarityPolicy) (SimilarityStats, int) {
	stats := SimilarityStats{}
	for source, records := range lists {
		admitted := 0
		for i := range records {
			records[i].Reciprocal = false
			for _, reverse := range lists[records[i].Target] {
				if reverse.Target == source {
					records[i].Reciprocal = true
					break
				}
			}
			if policy.RequireReciprocal && !records[i].Reciprocal {
				continue
			}
			admitted++
			stats.Records++
			if records[i].Reciprocal {
				stats.Reciprocal++
			}
		}
		if admitted > 0 {
			stats.Sources++
		}
	}
	return stats, stats.Records
}
