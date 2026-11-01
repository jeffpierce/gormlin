package palace

// Provenance: ported from gormlin-app internal/palace/similarity_stats.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-port-manifest.v1.md §6. similarity_staleness.go
// does not port: StaleVectors and its
// VectorProvenance-keyed partition are subsumed by the projection seam's
// View.VectorCohorts (ruling 4/5) — the zero cohort is unrecorded_provenance,
// any other cohort is other_cohort, both counted with no memory walk — which
// is the wire shape's cohort-coverage half, read from the index-coverage
// projection rather than computed here (palace-similarity.v1.md, "Identity").
// The embedder-side VectorProvenance() methods (OllamaEmbedder,
// ResilientEmbedder, batchAdapter) do not port either: W's pinned embedding
// profile supplies the cohort, and a cohort change is a whole-state discard,
// never a per-vector restamp.
//
// Stats itself is adapted from a *SimilarityIndex method to a pure function
// over the projection's own built state, since SimilarityIndex is not
// admitted (palace-similarity.v1.md, "State ownership"). Phantom is removed:
// a whole-view rebuild cannot hold a source the View does not contain, so it
// is structurally zero and is not reported (palace-similarity.v1.md,
// "State ownership").

// similarityComputeStats returns exact counts over one database's built
// neighborhoods: Sources is the number of sources with at least one admitted
// record (an empty neighborhood is never stored — see similarity_projection.go),
// Records is the total admitted record count, and Reciprocal counts records
// whose Reciprocal flag is set.
func similarityComputeStats(neighbors map[int64][]SimilarityRecord) SimilarityStats {
	stats := SimilarityStats{Sources: len(neighbors)}
	for _, records := range neighbors {
		stats.Records += len(records)
		for _, record := range records {
			if record.Reciprocal {
				stats.Reciprocal++
			}
		}
	}
	return stats
}
