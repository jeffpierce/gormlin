package seam

import "context"

// palace_similarity.go — Gormlin-native; nothing ported.
// The sole authoritative wire definition for gormlin.palace.similarity.neighbors.v1
// and gormlin.palace.similarity.stats.v1, and the palace_similarity agent
// tool's neighbors/stats actions.
// PalaceSimilarityService is query-only: there is no command
// schema, because the projection writes nothing. No View, ViewSet or
// Generation crosses this port (internal/palace never leaves internal/palace);
// every reply is a copied, bounded, typed summary.
// Scores are labeled similarity, never confidence or
// relevance.

// PalaceSimilarityService is implemented by the similarity leaf's Gormlin-native
// service (internal/palace/similarity_service.go) and is the one port both
// the bridge query and the palace_similarity agent tool call.
type PalaceSimilarityService interface {
	SimilarityNeighbors(context.Context, PalaceSimilarityNeighborsRequest) (PalaceSimilarityNeighborsReply, error)
	SimilarityStats(context.Context, PalaceSimilarityStatsRequest) (PalaceSimilarityStatsReply, error)
}

// PalaceSimilarityFreshness is "current" (rebuild to the current Generation
// first, or refuse) or "stamped" (answer from the built Generation and name
// it) — the projection's freshness, spelled on the wire.
type PalaceSimilarityFreshness string

const (
	PalaceSimilarityFreshnessCurrent PalaceSimilarityFreshness = "current"
	PalaceSimilarityFreshnessStamped PalaceSimilarityFreshness = "stamped"
)

// PalaceSimilarityNeighborsRequest is gormlin.palace.similarity.neighbors.v1's
// request. memory_id must be positive; limit is 1..100, default 20;
// min_score must be finite; freshness defaults to stamped.
type PalaceSimilarityNeighborsRequest struct {
	Database        string                    `json:"database"`
	MemoryID        int64                     `json:"memory_id"`
	Limit           int                       `json:"limit"`
	IncludeArchived bool                      `json:"include_archived"`
	MinScore        float64                   `json:"min_score"`
	ReciprocalOnly  bool                      `json:"reciprocal_only"`
	Freshness       PalaceSimilarityFreshness `json:"freshness"`
}

// PalaceSimilarityStatsRequest is gormlin.palace.similarity.stats.v1's request.
type PalaceSimilarityStatsRequest struct {
	Database  string                    `json:"database"`
	Freshness PalaceSimilarityFreshness `json:"freshness"`
}

// PalaceSimilarityGeneration is the copied, Palace-internal-free provenance
// stamp every reply carries.
type PalaceSimilarityGeneration struct {
	Sequence      uint64 `json:"sequence"`
	Digest        string `json:"digest"`
	GraphRevision uint64 `json:"graph_revision"`
}

// PalaceSimilarityCohort is the compatibility gate a built state was scanned
// under: model, input scheme and dimensions. ModelDigest stays on the wire for
// compatibility but is not part of cohort identity: no digest is read, and the
// host leaves it empty.
type PalaceSimilarityCohort struct {
	Model       string `json:"model"`
	InputScheme string `json:"input_scheme"`
	ModelDigest string `json:"model_digest"`
	Dimensions  int    `json:"dimensions"`
}

// PalaceSimilarityPolicy is the admission policy a built state was scanned
// under.
type PalaceSimilarityPolicy struct {
	Threshold         float64 `json:"threshold"`
	TopK              int     `json:"top_k"`
	Margin            float64 `json:"margin"`
	RequireReciprocal bool    `json:"require_reciprocal"`
}

// PalaceSimilarityOtherCohort is one non-matching cohort's population count,
// part of the cohort-coverage fields read from the index-coverage projection
// rather than counted a second time.
type PalaceSimilarityOtherCohort struct {
	Model       string `json:"model"`
	InputScheme string `json:"input_scheme"`
	ModelDigest string `json:"model_digest"`
	Dimensions  int    `json:"dimensions"`
	Memories    int    `json:"memories"`
	Archived    int    `json:"archived"`
}

// PalaceSimilarityRecord is one derived neighbor on the wire. Band is
// "duplicate" at a score of 0.95 or more, otherwise "similar".
type PalaceSimilarityRecord struct {
	TargetID   int64   `json:"target_id"`
	Score      float64 `json:"score"`
	Rank       int     `json:"rank"`
	Reciprocal bool    `json:"reciprocal"`
	Margin     float64 `json:"margin"`
	Band       string  `json:"band"`
}

// PalaceSimilarityNeighborsReply is gormlin.palace.similarity.neighbors.v1's
// reply. CohortMemories, CohortArchived, OtherCohorts and UnrecordedProvenance
// are the index-coverage projection's counts. They are omitted when
// CoverageUnavailable explains why the independent coverage read did not match.
type PalaceSimilarityNeighborsReply struct {
	Database             string                               `json:"database"`
	LimitAdjustment      *PalaceLimitAdjustment               `json:"limit_adjustment,omitempty"`
	Generation           PalaceSimilarityGeneration           `json:"generation"`
	Cohort               PalaceSimilarityCohort               `json:"cohort"`
	Policy               PalaceSimilarityPolicy               `json:"policy"`
	ConfigRevision       uint64                               `json:"config_revision"`
	State                string                               `json:"state"`
	BuiltAt              string                               `json:"built_at"`
	Records              []PalaceSimilarityRecord             `json:"records"`
	Total                int                                  `json:"total"`
	Returned             int                                  `json:"returned"`
	CohortMemories       *int                                 `json:"cohort_memories,omitempty"`
	CohortArchived       *int                                 `json:"cohort_archived,omitempty"`
	OtherCohorts         []PalaceSimilarityOtherCohort        `json:"other_cohorts,omitempty"`
	UnrecordedProvenance *int                                 `json:"unrecorded_provenance,omitempty"`
	CoverageUnavailable  *PalaceSimilarityCoverageUnavailable `json:"coverage_unavailable,omitempty"`
	// CoverageStamp describes the independently built coverage projection whose
	// counts are attached. It must match this reply's snapshot and cohort.
	CoverageStamp *PalaceSimilarityCoverageStamp `json:"coverage_stamp,omitempty"`
	// Exploration is true when the caller asked below the policy threshold
	// (a non-zero min_score under it) or for archived memories: the records
	// then come from a direct scan at ExplorationThreshold, not the projection
	// that graph traversal uses.
	Exploration          bool    `json:"exploration"`
	ExplorationThreshold float64 `json:"exploration_threshold,omitempty"`
	// Cause says why Records is empty: vector_pending (State is then
	// "pending" and EmbeddingState/EmbeddingCause name the memory's automatic
	// embedding job), vector_unusable, memory_archived,
	// memory_authority_excluded, memory_missing or no_neighbors_above_threshold.
	Cause          string `json:"cause,omitempty"`
	EmbeddingState string `json:"embedding_state,omitempty"`
	EmbeddingCause string `json:"embedding_cause,omitempty"`
}

// PalaceSimilarityCoverageUnavailable explains an omitted set of coverage
// counts without discarding the neighbors from the same reply.
type PalaceSimilarityCoverageUnavailable struct {
	Note  string `json:"note"`
	Cause string `json:"cause"`
}

type PalaceSimilarityCoverageStamp struct {
	Generation     PalaceIndexCoverageGeneration `json:"generation"`
	Cohort         PalaceIndexCoverageCohort     `json:"cohort"`
	ConfigRevision uint64                        `json:"config_revision"`
	State          string                        `json:"state"`
	BuiltAt        string                        `json:"built_at"`
	PinStatus      string                        `json:"pin_status,omitempty"`
	PinCause       string                        `json:"pin_cause,omitempty"`
}

// PalaceSimilarityStatsReply is gormlin.palace.similarity.stats.v1's reply.
type PalaceSimilarityStatsReply struct {
	Database       string                     `json:"database"`
	Generation     PalaceSimilarityGeneration `json:"generation"`
	Cohort         PalaceSimilarityCohort     `json:"cohort"`
	Policy         PalaceSimilarityPolicy     `json:"policy"`
	ConfigRevision uint64                     `json:"config_revision"`
	State          string                     `json:"state"`
	BuiltAt        string                     `json:"built_at"`
	Sources        int                        `json:"sources"`
	Records        int                        `json:"records"`
	Reciprocal     int                        `json:"reciprocal"`
	Entries        int                        `json:"entries"`
	ApproxBytes    int64                      `json:"approx_bytes"`
	RebuildMillis  int64                      `json:"rebuild_millis"`
}
