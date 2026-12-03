package palace

// similarity_rows.go — Gormlin-native. Whole-row scoring for the incremental
// update (similarity_maintain.go): one changed memory against every eligible
// memory is one row, O(n) pairs, with the same exact per-pair sum the full
// build uses (similarity_kernel.go), so score(i, j) here is bit-identical to
// score(j, i) there.

import (
	"context"
	"sync"
	"sync/atomic"
)

// similarityRowResult is one scored row: its raw top-K and, when asked for,
// every (target, score) at or above the threshold, in column order.
type similarityRowResult struct {
	top      []similarityCandidate
	admitted []similarityCandidate
}

// scoreRows scores each row in rows (corpus indexes) against every column,
// spread over workers. A cancelled context stops between rows.
func (c *similarityCorpus) scoreRows(ctx context.Context, rows []int, policy SimilarityPolicy, keepAdmitted bool, workers int) ([]similarityRowResult, error) {
	out := make([]similarityRowResult, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	workers = max(1, min(workers, len(rows)))
	var next atomic.Int64
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			scores := make([]float64, len(c.ids))
			for {
				q := int(next.Add(1) - 1)
				if q >= len(rows) {
					return
				}
				if err := memoryContext(ctx); err != nil {
					errs[w] = err
					return
				}
				out[q] = c.rowResult(rows[q], scores, policy, keepAdmitted)
			}
		}(w)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (c *similarityCorpus) rowResult(i int, scores []float64, policy SimilarityPolicy, keepAdmitted bool) similarityRowResult {
	c.rowScores(i, scores)
	var result similarityRowResult
	if policy.TopK <= 0 {
		return result
	}
	for j, score := range scores {
		if j == i || !similarityScanAdmits(score, policy) {
			continue
		}
		candidate := similarityCandidate{target: c.ids[j], score: score}
		result.top = similarityInsertTopK(result.top, candidate, policy.TopK)
		if keepAdmitted {
			result.admitted = append(result.admitted, candidate)
		}
	}
	return result
}

// rowScores fills out[j] with score(i, j) for every column j.
func (c *similarityCorpus) rowScores(i int, out []float64) {
	a, n, ni := c.vectors[i], len(c.ids), c.norms[i]
	j := 0
	for ; j+4 <= n; j += 4 {
		d0, d1, d2, d3 := similarityDot1x4(a, c.vectors[j], c.vectors[j+1], c.vectors[j+2], c.vectors[j+3])
		out[j] = d0 / (ni * c.norms[j])
		out[j+1] = d1 / (ni * c.norms[j+1])
		out[j+2] = d2 / (ni * c.norms[j+2])
		out[j+3] = d3 / (ni * c.norms[j+3])
	}
	for ; j < n; j++ {
		out[j] = similarityDot(a, c.vectors[j]) / (ni * c.norms[j])
	}
}
