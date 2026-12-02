package palace

// Provenance: ported from the earlier implementation (2026-09-21).
// Adaptation at the type seam only: MemoryRef{DB,ID} becomes a bare int64 (a v1
// neighborhood never crosses databases; the database is View.Database()).
// VectorProvenance is dropped — subsumed by the projection seam's VectorCohort:
// one built state is one cohort, so a per-record provenance restamp is no
// longer needed. SimilarityIndex, SimilarityWriteHook,
// ErrStaleSimilarityRevision, SimilarityRebuildMode, SimilarityRebuildReport,
// StaleVectorReport and AmbiguousEdge are not admitted — a projection never
// writes, has no mutation path, and the earlier write-hook/rebuild-apply
// machinery has no seam-side counterpart. SimilarityStats drops
// StaleVectors/UnknownModel/Phantom: those become the cohort-coverage fields
// (cohort_memories, cohort_archived, other_cohorts, unrecorded_provenance),
// read from the index-coverage projection, not counted here a second time.

// SimilarityRecord is one derived neighbor of a source memory. Target is the
// neighbor's memory ID within the one database and one cohort a built state
// covers.
type SimilarityRecord struct {
	Target     int64
	Score      float64
	Rank       int
	Reciprocal bool
	Margin     float64
}

// SimilarityNeighborhood is the per-source posting list. There is no
// per-neighborhood provenance stamp: the whole built state is one cohort,
// named once by the projection's BuiltUnder.
type SimilarityNeighborhood struct {
	Source  int64
	Records []SimilarityRecord
}

// SimilarityPolicy is the admission policy for the scan: Threshold, TopK,
// Margin, RequireReciprocal. These are the palace.similarity.* configuration
// fields; DefaultSimilarityPolicy names their v1 defaults.
type SimilarityPolicy struct {
	Threshold         float64
	Margin            float64
	RequireReciprocal bool
	TopK              int
}

// DefaultSimilarityPolicy is the earlier live DefaultAutoLinkThreshold and
// autoLinkTopK (dbmanager_similarity.go's similarityProjectionPolicy), so a
// ported state contains what the earlier index contained until the
// configuration authority owner wires a live palace.similarity.* reader.
//
// The threshold moved from 0.60 to 0.65 on 2026-12-01 (Jeff, Option C): the
// projection compares stored documents with each other, and measured
// doc-vs-doc on qwen3-embedding:0.6b the cross-topic maximum is 0.604, so 0.60
// admitted unrelated pairs. 0.60 was the earlier query-vs-document workaround.
func DefaultSimilarityPolicy() SimilarityPolicy {
	return SimilarityPolicy{Threshold: 0.65, TopK: 10, Margin: 0, RequireReciprocal: false}
}

// SimilarityDuplicateBand is the score at and above which a neighbor is
// reported as a near-duplicate rather than merely similar (doc-vs-doc: a
// one-sentence edit measured 0.963, a paraphrase 0.865).
const SimilarityDuplicateBand = 0.95

// similarityBand names a score's band for the wire.
func similarityBand(score float64) string {
	if score >= SimilarityDuplicateBand {
		return "duplicate"
	}
	return "similar"
}

// SimilarityQueryOptions bounds a neighborhood read.
type SimilarityQueryOptions struct {
	Limit           int
	IncludeArchived bool
	MinScore        float64
	ReciprocalOnly  bool
}

// SimilarityStats are exact counts over one database's built projection
// state. Cohort coverage (cohort_memories, cohort_archived, other_cohorts,
// unrecorded_provenance) is a separate wire concern, sourced from the
// index-coverage projection.
type SimilarityStats struct {
	Sources    int
	Records    int
	Reciprocal int
}
