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
func DefaultSimilarityPolicy() SimilarityPolicy {
	return SimilarityPolicy{Threshold: 0.60, TopK: 10, Margin: 0, RequireReciprocal: false}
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
