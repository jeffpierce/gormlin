package palace

// index_coverage_diagnostics.go — the wire reply builder and the two
// diagnostics the projection requires, split out of index_coverage.go for the
// 300-line file limit.
// Gormlin-native; nothing ported.
//
// Subjects, content, keywords, vector components and credential material
// never appear here; memory IDs are operation-scoped fields on the reply
// itself, never a metric label on a log line.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reply converts one built state into the bounded wire summary. sampleLimit
// of zero omits both sample pages, matching the contract's "no sample_limit,
// no sample" default.
func (p *IndexCoverage) reply(database string, st *indexCoverageState, sampleLimit int) seam.PalaceIndexCoverageReply {
	out := seam.PalaceIndexCoverageReply{
		Database: database,
		Generation: seam.PalaceIndexCoverageGeneration{Sequence: st.generation.Sequence,
			Digest: st.generation.Digest, GraphRevision: st.generation.GraphRevision},
		Cohort: seam.PalaceIndexCoverageCohort{Model: st.builtUnder.Cohort.Model, InputScheme: st.builtUnder.Cohort.InputScheme,
			ModelDigest: st.builtUnder.Cohort.ModelDigest, Dimensions: st.builtUnder.Cohort.Dimensions},
		ConfigRevision: st.builtUnder.ConfigRevision,
		State:          string(st.state),
		Memories:       st.counts.Memories, Archived: st.counts.Archived, Foundational: st.counts.Foundational,
		Embedded: st.counts.Embedded, Missing: st.counts.Missing,
		LegacyUnrecorded: st.counts.LegacyUnrecorded, NonFinite: st.counts.NonFinite,
		EmbeddedArchived: st.counts.EmbeddedArchived,
	}
	if !st.builtAt.IsZero() {
		out.BuiltAt = st.builtAt.Format(time.RFC3339Nano)
	}
	if st.counts.Memories > 0 {
		pct := float64(st.counts.Embedded) / float64(st.counts.Memories) * 100
		out.CoveragePercent = &pct
	}
	out.OtherCohorts = make([]seam.PalaceIndexCoverageOtherCohort, 0, len(st.counts.OtherCohorts))
	for _, stat := range st.counts.OtherCohorts {
		out.OtherCohorts = append(out.OtherCohorts, seam.PalaceIndexCoverageOtherCohort{
			PalaceIndexCoverageCohort: seam.PalaceIndexCoverageCohort{Model: stat.Cohort.Model, InputScheme: stat.Cohort.InputScheme,
				ModelDigest: stat.Cohort.ModelDigest, Dimensions: stat.Cohort.Dimensions},
			Memories: stat.Memories, Archived: stat.Archived})
	}
	if sampleLimit > 0 {
		out.MissingSample, out.MissingSampleComplete = capIDs(st.missingSample, sampleLimit), st.counts.Missing
		out.LegacyUnrecordedSample, out.LegacyUnrecordedSampleComplete = capIDs(st.legacySample, sampleLimit), st.counts.LegacyUnrecorded
	}
	return out
}

func capIDs(ids []int64, limit int) []int64 {
	if limit >= len(ids) {
		return append([]int64(nil), ids...)
	}
	return append([]int64(nil), ids[:limit]...)
}

func cohortLabel(cohort VectorCohort) string {
	if cohort.Model == "" {
		return "none"
	}
	return cohort.Model + "/" + strconv.Itoa(cohort.Dimensions)
}

// diagnosticRebuild logs the seam's projection_rebuild line: identity,
// non-snapshot inputs, the state transition, every count, this projection's
// own retained-state accounting, duration and outcome.
func (p *IndexCoverage) diagnosticRebuild(database string, gen Generation, cohort VectorCohort, configRevision uint64,
	previous, next ProjectionState, counts indexCoverageCounts, started time.Time, outcome, cause string, st *indexCoverageState) {
	if p == nil || p.log == nil {
		return
	}
	entries, approxBytes := indexCoverageFootprint(st)
	args := []any{"module", string(seam.ModulePalaceIndexCoverage), "operation", "projection_rebuild",
		"projection", "index_coverage", "database", database,
		"gen_seq", gen.Sequence, "digest", projectionDigestPrefix(gen.Digest), "graph_revision", gen.GraphRevision,
		"config_revision", configRevision, "cohort", cohortLabel(cohort),
		"state", string(previous) + "->" + string(next),
		"memories", counts.Memories, "embedded", counts.Embedded,
		"embedded_archived", counts.EmbeddedArchived, "missing", counts.Missing,
		"other_cohorts", len(counts.OtherCohorts), "legacy_unrecorded", counts.LegacyUnrecorded, "non_finite", counts.NonFinite,
		"entries", entries, "approx_bytes", approxBytes,
		"duration_ms", time.Since(started).Milliseconds(), "outcome", outcome}
	if cause != "" {
		args = append(args, "cause", cause)
	}
	if outcome == "error" {
		p.log.Warn("palace projection_rebuild", args...)
		return
	}
	p.log.Info("palace projection_rebuild", args...)
}

// diagnosticRead logs the seam's projection_read line. op is a per-call
// correlation id, not a retained identity.
func (p *IndexCoverage) coverageReadOperation() string {
	if p == nil {
		return ""
	}
	return fmt.Sprintf("cov-%06x", p.nextOperation())
}

func (p *IndexCoverage) diagnosticRead(op, database, freshness string, sampleLimit int, st *indexCoverageState, coveragePercent *float64, started time.Time) {
	if p == nil || p.log == nil {
		return
	}
	args := []any{"module", string(seam.ModulePalaceIndexCoverage), "operation", "projection_read",
		"projection", "index_coverage", "database", coverageLogIdentifier(database), "op", op, "freshness", freshness,
		"gen_seq", st.generation.Sequence, "digest", projectionDigestPrefix(st.generation.Digest), "graph_revision", st.generation.GraphRevision,
		"config_revision", st.builtUnder.ConfigRevision, "cohort", coverageLogCohort(st.builtUnder.Cohort),
		"state", st.state, "embedded", st.counts.Embedded, "missing", st.counts.Missing, "sample_limit", sampleLimit,
		"duration_ms", time.Since(started).Milliseconds(), "outcome", "ok"}
	if coveragePercent != nil {
		args = append(args, "coverage_percent", *coveragePercent)
	}
	p.log.Info("palace projection_read", args...)
}

// diagnosticReadFailure uses a closed cause vocabulary and bounded identifiers;
// raw dependency errors and request contents must not enter diagnostics.
func (p *IndexCoverage) diagnosticReadFailure(op, database, freshness string, sampleLimit int, revision uint64,
	cohort VectorCohort, started time.Time, err error) {
	if p == nil || p.log == nil {
		return
	}
	switch freshness {
	case "":
		freshness = string(FreshnessStamped)
	case string(FreshnessCurrent), string(FreshnessStamped), "scoped":
	default:
		freshness = "invalid"
	}
	cause, outcome := "read_failed", "refused"
	if errors.Is(err, context.Canceled) {
		cause, outcome = "cancelled", "cancelled"
	} else if errors.Is(err, context.DeadlineExceeded) {
		cause, outcome = "deadline_exceeded", "cancelled"
	} else {
		var typed seam.TypedError
		var typedPtr *seam.TypedError
		if errors.As(err, &typed) {
			cause = coverageDiagnosticCause(typed.UnderlyingCause.Type)
		} else if errors.As(err, &typedPtr) && typedPtr != nil {
			cause = coverageDiagnosticCause(typedPtr.UnderlyingCause.Type)
		}
	}
	args := []any{"module", string(seam.ModulePalaceIndexCoverage), "operation", "projection_read",
		"projection", "index_coverage", "database", coverageLogIdentifier(database), "op", op,
		"freshness", freshness, "sample_limit", sampleLimit, "config_revision", revision,
		"cohort", coverageLogCohort(cohort), "duration_ms", time.Since(started).Milliseconds(),
		"outcome", outcome, "cause", cause}
	if outcome == "cancelled" {
		p.log.Info("palace projection_read", args...)
	} else {
		p.log.Warn("palace projection_read", args...)
	}
}

func coverageDiagnosticCause(cause string) string {
	switch cause {
	case "invalid_request", "store_unavailable", CauseProjectionUnavailable, CauseProjectionStale,
		CauseProjectionRebuilding, CauseProjectionViewReleased, CauseProjectionBoundExceeded:
		return cause
	default:
		return "read_failed"
	}
}

func coverageLogIdentifier(value string) string {
	if len(value) > 256 || !utf8.ValidString(value) {
		return "[invalid]"
	}
	for _, r := range value {
		if !unicode.IsPrint(r) {
			return "[invalid]"
		}
	}
	return value
}

func coverageLogCohort(cohort VectorCohort) string {
	if len(cohort.Model) > 240 {
		return "[invalid]"
	}
	return coverageLogIdentifier(cohortLabel(cohort))
}
