package palace

// Provenance: ported from gormlin-app internal/palace/dense_candidates.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-recall.v1.md, stage 4 (dense arm): "Dense scans
// only the caller's cohort, uses raw cosine that is never centered, clamped
// or rescaled, orders by descending cosine then ascending ID, and truncates
// to the arm bound; a zero-norm query yields no candidates and is counted in
// no exclusion bucket."
//
// Adaptation at the type seam (contracts/catalog/palace-port-manifest.v1.md):
// the Engine method and its e.mu.RLock become a free function over
// View.EachVector; DenseVectorSpace{Dims} becomes VectorCohort; the
// model-mismatch count becomes the out-of-cohort count from
// View.VectorCohorts, read by the caller rather than counted again here —
// EachVector only ever yields vectors already in the requested cohort, so
// this function has no missing/mismatch bucket left to report.
// EachVector yields the archived flag with the vector (ruling 5), so no
// Memory(id) lookup is needed for an archive gate; here archive and every
// other pool-predicate rule (stage 2) are already decided by pool
// membership, so a vector is kept only when its ID is in the caller's pool.

import (
	"context"
	"math"
	"sort"
)

// DenseCandidate is one raw-cosine result from the dense candidate arm.
// RawCosine is never centered, clamped, rescaled, or normalized against the
// other candidates.
type DenseCandidate struct {
	ID        int64
	RawCosine float64
	Cohort    VectorCohort
}

// DenseCandidateReport contains the dense arm's ranked candidates. Missing
// and out-of-cohort accounting comes from the caller's own
// View.VectorCohorts read (palace-index-coverage.v1.md), never repeated
// here.
type DenseCandidateReport struct {
	Candidates []DenseCandidate
}

// DenseCandidates returns up to k pool members ranked by raw cosine
// similarity to query, scanning only the named cohort of view. It is
// candidate generation only: no scoring arm is merged and no access
// statistic is touched. Ties are deterministic by ascending memory ID.
//
// pool is the stage-2 candidate pool (already archive- and predicate-exact
// exclusion-filtered); a vector outside the pool never becomes a candidate,
// matching Stage 2's rule that an excluded document cannot consume a result
// slot in any arm.
func DenseCandidates(ctx context.Context, view View, cohort VectorCohort, pool map[int64]Memory, query []float32, k int) (DenseCandidateReport, error) {
	report := DenseCandidateReport{}
	if view == nil || len(pool) == 0 || k <= 0 {
		return report, nil
	}

	queryNorm := denseL2Norm(query)
	if queryNorm == 0 {
		return report, nil
	}

	err := view.EachVector(ctx, cohort, func(id int64, vector []float32, archived bool) bool {
		if _, ok := pool[id]; !ok {
			return true
		}
		report.Candidates = append(report.Candidates, DenseCandidate{
			ID:        id,
			RawCosine: denseCosine(query, vector, queryNorm),
			Cohort:    cohort,
		})
		return true
	})
	if err != nil {
		return DenseCandidateReport{}, err
	}

	sort.Slice(report.Candidates, func(i, j int) bool {
		left, right := report.Candidates[i], report.Candidates[j]
		if left.RawCosine != right.RawCosine {
			return left.RawCosine > right.RawCosine
		}
		return left.ID < right.ID
	})
	if len(report.Candidates) > k {
		report.Candidates = report.Candidates[:k]
	}
	return report, nil
}

// denseCosine computes dot(a, b) / (aNorm * norm(b)). aNorm is pre-computed
// for the query vector, matching the quarry's cosineSimilarity signature.
func denseCosine(a, b []float32, aNorm float32) float64 {
	bNorm := denseL2Norm(b)
	if bNorm == 0 {
		return 0
	}
	var dot float32
	for i := range a {
		dot += a[i] * b[i]
	}
	return float64(dot) / float64(aNorm*bNorm)
}

// denseL2Norm returns the Euclidean norm of a vector.
func denseL2Norm(v []float32) float32 {
	var sum float32
	for _, x := range v {
		sum += x * x
	}
	return float32(math.Sqrt(float64(sum)))
}
