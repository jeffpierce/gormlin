package seam

// PalaceRecallCoverage describes the eligible recall pool of one pinned
// database generation, with the authoritative scoped projection receipt.
type PalaceRecallCoverage struct {
	Projection   *PalaceScopedIndexCoverageReply `json:"projection,omitempty"`
	Generation   PalaceRecallGeneration          `json:"generation"`
	Profile      PalaceEmbeddingProfile          `json:"profile"`
	Archive      PalaceArchive                   `json:"archive"`
	Eligible     int                             `json:"eligible"`
	Embedded     *int                            `json:"embedded,omitempty"`
	Missing      int                             `json:"missing"`
	Incompatible *int                            `json:"incompatible,omitempty"`
	CohortReady  bool                            `json:"cohort_ready"`
	Degradation  *PalaceRecallDegradation        `json:"degradation,omitempty"`
}
