package seam

// PalaceScopedIndexCoverageReply is an ephemeral coverage-owner result for an
// explicitly qualified pool on one held generation. Unknown cohort-dependent
// values are omitted; a known zero is represented by a pointer to zero.
type PalaceScopedIndexCoverageReply struct {
	Database         string                           `json:"database"`
	Scope            string                           `json:"scope"`
	Archive          PalaceArchive                    `json:"archive"`
	Generation       PalaceIndexCoverageGeneration    `json:"generation"`
	Cohort           PalaceIndexCoverageCohort        `json:"cohort"`
	ConfigRevision   uint64                           `json:"config_revision"`
	State            string                           `json:"state"`
	BuiltAt          string                           `json:"built_at"`
	CohortQualified  bool                             `json:"cohort_qualified"`
	Memories         int                              `json:"memories"`
	Archived         int                              `json:"archived"`
	Foundational     int                              `json:"foundational"`
	Embedded         *int                             `json:"embedded,omitempty"`
	EmbeddedArchived *int                             `json:"embedded_archived,omitempty"`
	Missing          int                              `json:"missing"`
	LegacyUnrecorded int                              `json:"legacy_unrecorded"`
	NonFinite        int                              `json:"non_finite"`
	CoveragePercent  *float64                         `json:"coverage_percent,omitempty"`
	OtherCohorts     []PalaceIndexCoverageOtherCohort `json:"other_cohorts,omitempty"`
}
