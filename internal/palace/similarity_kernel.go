package palace

// similarity_kernel.go — Gormlin-native. The exact all-pairs build of the
// similarity projection, blocked and parallel (gormlin_bugs:580, jeff:227
// option C, jeff:228): the first build of a 30k-memory palace compared every
// ordered pair on one core (708 s).
//
// Exactness. corpus.score(i, j) is dot/(norm_i*norm_j) with dot summed in
// float64 in index order. A product float64(a)*float64(b) of two float32
// values is exact, so the micro-kernels here, which interleave several
// independent pairs but keep each pair's own sum sequential in index order,
// give the bit-identical dot, and score(i,j) == score(j,i). Each unordered pair
// is therefore scored once and offered to both rows. The top-K under the total
// order (score descending, then target ascending) is unique, so the order the
// offers arrive in changes no list. The result equals corpus.shape for every
// source (similarity_kernel_equiv_test.go).

import (
	"context"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

// similarityBlockRows is how many source rows one worker scores against the
// columns in one unit of work: 32 vectors stay in L2 while 4 columns stream.
const similarityBlockRows = 32

// similarityCandidate is one pre-margin top-K entry of a source.
type similarityCandidate struct {
	target int64
	score  float64
}

// similarityOutranks reports whether a ranks ahead of b: higher score, or the
// same score and the lower target id (corpus.shape's order).
func similarityOutranks(a, b similarityCandidate) bool {
	return a.score > b.score || (a.score == b.score && a.target < b.target)
}

// similarityInsertTopK inserts next into list (rank order, at most k long)
// exactly as corpus.shape does, reusing list's backing array.
func similarityInsertTopK(list []similarityCandidate, next similarityCandidate, k int) []similarityCandidate {
	at := 0
	for at < len(list) && similarityOutranks(list[at], next) {
		at++
	}
	if at >= k {
		return list
	}
	if len(list) < k {
		list = append(list, similarityCandidate{})
	}
	copy(list[at+1:], list[at:len(list)-1])
	list[at] = next
	return list
}

// similarityRowTopK is one source's running list during a parallel build.
// floor is the K-th score once the list is full (-Inf before), read without
// the lock: it only rises, so a stale read admits an offer the lock then
// rejects, never the other way round.
type similarityRowTopK struct {
	mu    sync.Mutex
	floor atomic.Uint64
	list  []similarityCandidate
}

func (r *similarityRowTopK) offer(next similarityCandidate, k int) {
	if next.score < math.Float64frombits(r.floor.Load()) {
		return
	}
	r.mu.Lock()
	r.list = similarityInsertTopK(r.list, next, k)
	if len(r.list) == k {
		r.floor.Store(math.Float64bits(r.list[k-1].score))
	}
	r.mu.Unlock()
}

// similarityProgress is a build's progress, read by degraded replies and the
// progress log while workers add to it.
type similarityProgress struct {
	rowsDone, rowsTotal, pairsDone, pairsTotal atomic.Int64
}

// similarityBuildWorkers is the parallelism of a build: half the logical CPUs
// (the machine is shared with the operator's own work), at least one.
func similarityBuildWorkers(rows int) int {
	workers := runtime.GOMAXPROCS(0) / 2
	if blocks := (rows + similarityBlockRows - 1) / similarityBlockRows; workers > blocks {
		workers = blocks
	}
	return max(workers, 1)
}

// similarityAllPairs returns every source's raw (pre-margin) top-K list,
// indexed like c.ids. A cancelled context stops the workers between blocks.
func similarityAllPairs(ctx context.Context, c *similarityCorpus, policy SimilarityPolicy, workers int, progress *similarityProgress) ([][]similarityCandidate, error) {
	n := len(c.ids)
	out := make([][]similarityCandidate, n)
	if progress != nil {
		progress.rowsTotal.Store(int64(n))
		progress.pairsTotal.Store(int64(n) * int64(max(n-1, 0)) / 2)
	}
	if policy.TopK <= 0 || n < 2 {
		return out, memoryContext(ctx)
	}
	rows := make([]similarityRowTopK, n)
	negInf := math.Float64bits(math.Inf(-1))
	for i := range rows {
		rows[i].floor.Store(negInf)
	}
	blocks := (n + similarityBlockRows - 1) / similarityBlockRows
	var next atomic.Int64
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for {
				b := int(next.Add(1) - 1)
				if b >= blocks {
					return
				}
				if err := memoryContext(ctx); err != nil {
					errs[w] = err
					return
				}
				r0 := b * similarityBlockRows
				r1 := min(r0+similarityBlockRows, n)
				c.scoreBlock(rows, r0, r1, policy)
				if progress != nil {
					progress.rowsDone.Add(int64(r1 - r0))
					pairs := int64(0)
					for i := r0; i < r1; i++ {
						pairs += int64(n - i - 1)
					}
					progress.pairsDone.Add(pairs)
				}
			}
		}(w)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	for i := range rows {
		out[i] = rows[i].list
	}
	return out, memoryContext(ctx)
}

// scoreBlock scores rows [r0, r1) against every later column, each unordered
// pair once, and offers each admitted score to both of its rows.
func (c *similarityCorpus) scoreBlock(rows []similarityRowTopK, r0, r1 int, policy SimilarityPolicy) {
	n := len(c.ids)
	for j0 := r0; j0 < n; j0 += 4 {
		if j0+4 > n {
			for i := r0; i < r1; i++ {
				for j := max(j0, i+1); j < n; j++ {
					c.offerPair(rows, i, j, similarityDot(c.vectors[i], c.vectors[j]), policy)
				}
			}
			continue
		}
		b0, b1, b2, b3 := c.vectors[j0], c.vectors[j0+1], c.vectors[j0+2], c.vectors[j0+3]
		i := r0
		for ; i+1 < r1; i += 2 {
			if j0+3 <= i {
				continue
			}
			d00, d01, d02, d03, d10, d11, d12, d13 := similarityDot2x4(c.vectors[i], c.vectors[i+1], b0, b1, b2, b3)
			c.offerRow(rows, i, j0, d00, d01, d02, d03, policy)
			c.offerRow(rows, i+1, j0, d10, d11, d12, d13, policy)
		}
		if i < r1 && j0+3 > i {
			d0, d1, d2, d3 := similarityDot1x4(c.vectors[i], b0, b1, b2, b3)
			c.offerRow(rows, i, j0, d0, d1, d2, d3, policy)
		}
	}
}

// offerRow offers row i's four dots against columns j0..j0+3, keeping only the
// pairs with the column after the row (the other half is the column's row).
func (c *similarityCorpus) offerRow(rows []similarityRowTopK, i, j0 int, d0, d1, d2, d3 float64, policy SimilarityPolicy) {
	for q, dot := range [4]float64{d0, d1, d2, d3} {
		if j := j0 + q; j > i {
			c.offerPair(rows, i, j, dot, policy)
		}
	}
}

func (c *similarityCorpus) offerPair(rows []similarityRowTopK, i, j int, dot float64, policy SimilarityPolicy) {
	score := dot / (c.norms[i] * c.norms[j])
	if !similarityScanAdmits(score, policy) {
		return
	}
	rows[i].offer(similarityCandidate{target: c.ids[j], score: score}, policy.TopK)
	rows[j].offer(similarityCandidate{target: c.ids[i], score: score}, policy.TopK)
}

// similarityDot is corpus.score's sum: float64, sequential in index order.
func similarityDot(a, b []float32) float64 {
	b = b[:len(a)]
	var dot float64
	for k := range a {
		dot += float64(a[k]) * float64(b[k])
	}
	return dot
}

// similarityDot2x4 is eight independent similarityDot sums, two rows by four
// columns, each one sequential in index order.
func similarityDot2x4(a0, a1, b0, b1, b2, b3 []float32) (d00, d01, d02, d03, d10, d11, d12, d13 float64) {
	n := len(a0)
	a1, b0, b1, b2, b3 = a1[:n], b0[:n], b1[:n], b2[:n], b3[:n]
	for k := 0; k < n; k++ {
		x0, x1 := float64(a0[k]), float64(a1[k])
		y0, y1, y2, y3 := float64(b0[k]), float64(b1[k]), float64(b2[k]), float64(b3[k])
		d00 += x0 * y0
		d01 += x0 * y1
		d02 += x0 * y2
		d03 += x0 * y3
		d10 += x1 * y0
		d11 += x1 * y1
		d12 += x1 * y2
		d13 += x1 * y3
	}
	return
}

// similarityDot1x4 is four independent similarityDot sums, one row by four columns.
func similarityDot1x4(a, b0, b1, b2, b3 []float32) (d0, d1, d2, d3 float64) {
	n := len(a)
	b0, b1, b2, b3 = b0[:n], b1[:n], b2[:n], b3[:n]
	for k := 0; k < n; k++ {
		x := float64(a[k])
		d0 += x * float64(b0[k])
		d1 += x * float64(b1[k])
		d2 += x * float64(b2[k])
		d3 += x * float64(b3[k])
	}
	return
}
