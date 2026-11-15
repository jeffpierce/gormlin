package seam

// palace_index_coverage.go — the wire shape for the index-coverage
// projection.
//
// Gormlin-native file: the contract computes these counts fresh over the seam's
// View on every read; nothing ported. Nothing here is a View,
// a ViewSet or a Generation — internal/palace/projection.go's shapes never
// leave internal/palace — this is the bounded, typed summary a
// consumer outside internal/palace is handed instead. Strict JSON decoding,
// bounded payloads and unknown/trailing fields rejected are the caller's
// concern at the transport edge; this file only names the shape.

import "context"

// PalaceIndexCoverageQuery is the request: one explicitly named database, no
// wildcard and no catalog enumeration. SampleLimit bounds each sample page
// (0..100, default 0 meaning no sample page at all).
type PalaceIndexCoverageQuery struct {
	Database    string `json:"database"`
	Freshness   string `json:"freshness,omitempty"`
	SampleLimit int    `json:"sample_limit,omitempty"`
}

// PalaceIndexCoverageGeneration mirrors internal/palace.Generation's public
// fields only; it is a copy, never the internal type.
type PalaceIndexCoverageGeneration struct {
	Sequence      uint64 `json:"sequence"`
	Digest        string `json:"digest"`
	GraphRevision uint64 `json:"graph_revision"`
}

// PalaceIndexCoverageCohort mirrors internal/palace.VectorCohort's public
// fields for the wire.
type PalaceIndexCoverageCohort struct {
	Model       string `json:"model"`
	InputScheme string `json:"input_scheme"`
	ModelDigest string `json:"model_digest"`
	Dimensions  int    `json:"dimensions"`
}

// PalaceIndexCoverageOtherCohort is one non-pinned cohort observed in the
// snapshot: counted, never scored, never re-embedded, never treated as
// absence.
type PalaceIndexCoverageOtherCohort struct {
	PalaceIndexCoverageCohort
	Memories int `json:"memories"`
	Archived int `json:"archived"`
}

// PalaceIndexCoverageReply is the one definition of "how much of this
// database is embedded, and under which cohort" — the four listed consumers
// read this and compute nothing of their own.
//
// CoveragePercent is a pointer and absent (omitted) unless Memories is
// greater than zero, because a percentage of an empty database is not zero
// coverage.
type PalaceIndexCoverageReply struct {
	Database       string                        `json:"database"`
	Generation     PalaceIndexCoverageGeneration `json:"generation"`
	Cohort         PalaceIndexCoverageCohort     `json:"cohort"`
	ConfigRevision uint64                        `json:"config_revision"`
	State          string                        `json:"state"`
	BuiltAt        string                        `json:"built_at"`
	// PinStatus describes whether the live configuration was checked for this
	// read; the cohort and revision above always remain the built state's own.
	PinStatus string `json:"pin_status,omitempty"`
	PinCause  string `json:"pin_cause,omitempty"`

	Memories         int `json:"memories"`
	Archived         int `json:"archived"`
	Foundational     int `json:"foundational"`
	Embedded         int `json:"embedded"`
	Missing          int `json:"missing"`
	LegacyUnrecorded int `json:"legacy_unrecorded"`
	NonFinite        int `json:"non_finite"`
	// EmbeddedArchived is the archived subset OF THE PINNED COHORT: of the
	// `embedded` count, how many rows are archived. Archived above is
	// snapshot-wide and answers a different question, which is why both are
	// reported rather than one standing in for the other. It is the number
	// the similarity projection means by `cohort_archived`, so that
	// projection's consumer reads it from here instead of counting a second time.
	// It is zero when no cohort is pinned, which is the same state `embedded` is
	// zero for: an incomplete cohort could never legitimately match a stored
	// vector, so the pinned pass does not run.
	EmbeddedArchived int `json:"embedded_archived"`

	CoveragePercent *float64                         `json:"coverage_percent,omitempty"`
	OtherCohorts    []PalaceIndexCoverageOtherCohort `json:"other_cohorts"`

	MissingSample                  []int64 `json:"missing_sample,omitempty"`
	MissingSampleComplete          int     `json:"missing_sample_complete,omitempty"`
	LegacyUnrecordedSample         []int64 `json:"legacy_unrecorded_sample,omitempty"`
	LegacyUnrecordedSampleComplete int     `json:"legacy_unrecorded_sample_complete,omitempty"`
}

// PalaceIndexCoverageService is the one read action:
// bridge query gormlin.palace.index.coverage.v1, agent tool palace_index
// action coverage. It is a query, never a command.
type PalaceIndexCoverageService interface {
	ReadIndexCoverage(context.Context, PalaceIndexCoverageQuery) (PalaceIndexCoverageReply, error)
}
