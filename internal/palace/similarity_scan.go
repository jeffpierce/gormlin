package palace

import (
	"math"
	"sort"
)

// Provenance: ported from gormlin-app internal/palace/similarity_scan.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-port-manifest.v1.md §6. Seam adaptation:
// map[MemoryRef][]float32 becomes View.EachVector's
// candidate map, keyed by the bare int64 memory ID the caller (the similarity
// projection's Rebuild) has already gathered for one View's one cohort; the
// dimension-mismatch skip the quarry's ScanVectors performed by hand is now
// served upstream by the cohort gate, and the finite check by the View
// (palace-projection-seam.v1.md's EachVector). The zero-norm source skip and
// the deterministic score-descending/ID-ascending order port unchanged.
// The provenance parameter is dropped (similarity_types.go); a built state's
// cohort is named once by the caller's BuiltUnder, not per neighborhood.
//
// l2Norm and cosineSimilarity are inlined from the quarry's
// internal/palace/vector_store.go rather than a second port of that file:
// they are two small, self-contained expressions with no state and no other
// caller in this leaf, so porting the whole file would only add an unused
// surface. Names are similarity-prefixed to stay distinct from
// semantic_search.go's own unexported `cosine`, which is
// palace-semantic-retrieval.v1.md's file and not this leaf's to share or
// rename.
//
// Manifest row 254 names two tests travelling with this file:
// `similarity_scan_test.go` (carried, beside it) and `similarity_eval_test.go`.
// similarity_eval_test.go — not carried, covered by the value-level tests named
// below. The quarry file (1233 lines) is a wave-8 ABLATION AND
// MODEL-COMPARISON HARNESS, not a regression check: it authors a 130-memory
// synthetic fixture, sweeps threshold and margin, toggles reciprocal, and then
// embeds the whole fixture twice through a LIVE Ollama endpoint under two pulled
// models (quarry similarity_eval_test.go:868 `similarityEvalRequireModels`
// t.Fatalf's when `GET /api/tags` does not list `qwen3-embedding:0.6b` and
// `qwen3-embedding:4b`, and :901 `similarityEvalEmbedModel` times every embed
// call) to produce the wave-9 model-flip report. It also keys every vector by
// `MemoryRef{DB,ID}` across databases, which a v1 neighborhood never crosses
// (palace-similarity.v1.md, "Identity"), and composes the pipeline by hand
// because the quarry had no projection to run it through.
//
// Its four DETERMINISTIC controls — the only part that asserts a rule rather
// than measuring a number — are each asserted here at the layer W actually has,
// on hand-computed values and with no network call: threshold admission, the
// TopK cap, self-pair exclusion and the score-desc/ID-asc order in
// similarity_scan_test.go (TestScanVectorsHandComputed,
// TestScanVectorsThresholdBoundary, TestScanVectorsTopKCap,
// TestScanVectorsExcludesSelfPairs, TestScanVectorsDeterministicForRebuiltMaps);
// the margin control (quarry TestSimilarityEval_PipelineControl_Margin) in
// similarity_margin_test.go (TestComputeSimilarityMarginsHandComputed,
// TestSimilarityMarginFiltering, TestSimilarityMarginsTieHandling,
// TestSimilarityMarginZeroPolicyIsNoOp); the hub/reciprocal control (quarry
// TestSimilarityEval_PipelineControl_Hub) in similarity_reciprocal_test.go
// (TestMarkReciprocalHubHonorsCappedAdmittedSets,
// TestFilterSimilarityNeighborhoodsRequiresReciprocal,
// TestFilterSimilarityNeighborhoodsZeroPolicyIsNoOp); and the scan → margin →
// reciprocal composition the harness assembled by hand in
// similarity_projection_test.go's TestSimilarityProjectionRebuildRanksMarginsAndReciprocal
// against a real Store fixture. The measured axes are not replaced by anything
// here: they are a live-embedder measurement, which R51 assigns to W's own two
// fixtures and the contract's Witness section, not to a test.
//
// THE DROP ITSELF IS STILL THE PROJECT LEAD'S. This note records what is not carried and
// what covers each of its operative rules, as the port manifest's
// Provenance-header rule requires of any dropped quarry file; it does not
// declare the harness unnecessary. The quarry file is not deleted.

// ScanVectors projects a candidate vector set into deterministic, per-source
// cosine neighborhoods. It has no View or Store dependency: the caller owns
// the candidate snapshot (already confined to one cohort) and this function
// is pure over it. Vectors with incompatible dimensions and zero-norm source
// vectors cannot form a cosine pair and are skipped. Empty neighborhoods are
// omitted.
func ScanVectors(vecs map[int64][]float32, pol SimilarityPolicy) []SimilarityNeighborhood {
	if len(vecs) == 0 || pol.TopK <= 0 {
		return nil
	}

	sources := make([]int64, 0, len(vecs))
	for id := range vecs {
		sources = append(sources, id)
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i] < sources[j] })

	neighborhoods := make([]SimilarityNeighborhood, 0, len(sources))
	for _, source := range sources {
		sourceVector := vecs[source]
		sourceNorm := similarityL2Norm(sourceVector)
		if sourceNorm == 0 {
			continue
		}

		records := make([]SimilarityRecord, 0, len(sources)-1)
		for _, target := range sources {
			if target == source {
				continue
			}
			targetVector := vecs[target]
			if len(targetVector) != len(sourceVector) {
				continue
			}

			score := similarityCosine(sourceVector, targetVector, sourceNorm)
			if !similarityScanAdmits(score, pol) {
				continue
			}
			records = append(records, SimilarityRecord{
				Target: target,
				Score:  score,
			})
		}

		if len(records) == 0 {
			continue
		}
		sort.Slice(records, func(i, j int) bool {
			if records[i].Score != records[j].Score {
				return records[i].Score > records[j].Score
			}
			return records[i].Target < records[j].Target
		})
		if len(records) > pol.TopK {
			records = records[:pol.TopK]
		}
		for i := range records {
			records[i].Rank = i + 1
		}

		neighborhoods = append(neighborhoods, SimilarityNeighborhood{
			Source:  source,
			Records: records,
		})
	}
	return neighborhoods
}

// similarityScanAdmits is the threshold half of the pipeline's admission
// seam. Margin admission cannot run per-score here: it needs the sorted,
// capped record list, so the rebuild pipeline joins
// ApplySimilarityMarginPolicy after this scan and re-ranks from 1
// (palace-similarity.v1.md, "Algorithm and determinism"). Reciprocal marking
// stays a separate whole-corpus pass (MarkReciprocal), applied over the
// complete projection.
func similarityScanAdmits(score float64, pol SimilarityPolicy) bool {
	return score >= pol.Threshold
}

// similarityCosine computes dot(a, b) / (norm(a) * norm(b)). aNorm is
// pre-computed for the source vector so the O(n^2) scan pays for it once per
// source rather than once per pair.
func similarityCosine(a, b []float32, aNorm float32) float64 {
	bNorm := similarityL2Norm(b)
	if bNorm == 0 {
		return 0
	}
	var dot float32
	for i := range a {
		dot += a[i] * b[i]
	}
	return float64(dot) / float64(aNorm*bNorm)
}

// similarityL2Norm returns the Euclidean norm of a vector.
func similarityL2Norm(v []float32) float32 {
	var sum float32
	for _, x := range v {
		sum += x * x
	}
	return float32(math.Sqrt(float64(sum)))
}
