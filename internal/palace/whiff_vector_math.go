// W-native; no quarry provenance.
//
// whiff_vector_math.go declares the small vector-similarity helpers
// whiff_segmentation.go and whiff_redundancy.go both need
// (cosine similarity, L2 norm). The quarry's package-level `l2Norm` and
// `cosineSimilarity` (used unqualified by both ported files) live in a
// quarry file this leaf does not own and has not ported (the similarity
// leaf's math is expected to land its own copy). Names here are
// deliberately prefixed `whiff` rather than reusing the quarry's bare
// names, so a future similarity-leaf port of the same math cannot collide
// with this leaf's package-level declarations in `package palace`.
//
// Request: once the similarity or recall leaf lands a shared vector-math
// file, this file's two functions should be deleted and their two callers
// switched to import that shared definition instead of keeping a second
// copy, per CLAUDE.md's "keep one authoritative definition" rule.
package palace

import "math"

// whiffL2Norm returns the Euclidean norm of v.
func whiffL2Norm(v []float32) float64 {
	var sum float64
	for _, x := range v {
		f := float64(x)
		sum += f * f
	}
	return math.Sqrt(sum)
}

// whiffCosineSimilarity returns the cosine similarity between a and b.
// normA is the caller's already-computed norm of a, so a repeated
// comparison against many b's does not recompute it. Returns NaN when
// either side is degenerate (zero norm, mismatched length, or empty).
func whiffCosineSimilarity(a, b []float32, normA float64) float64 {
	if len(a) == 0 || len(a) != len(b) || normA == 0 {
		return math.NaN()
	}
	normB := whiffL2Norm(b)
	if normB == 0 {
		return math.NaN()
	}
	var dot float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
	}
	return dot / (normA * normB)
}
