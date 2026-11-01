package palace

// index_coverage_diagnostics.go — the wire reply builder and the two
// diagnostics contracts/catalog/palace-index-coverage.v1.md's Diagnostics
// section requires, split out of index_coverage.go for the 300-line rule.
// W-native, no quarry provenance.
//
// Subjects, content, keywords, vector components and credential material
// never appear here; memory IDs are operation-scoped fields on the reply
// itself, never a metric label on a log line.

import (
	"fmt"
	"strconv"
	"time"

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
	previous, next ProjectionState, counts indexCoverageCounts, started time.Time, outcome, cause string) {
	if p == nil || p.log == nil {
		return
	}
	entries := len(counts.OtherCohorts)
	args := []any{"module", string(seam.ModulePalaceIndexCoverage), "operation", "projection_rebuild",
		"projection", "index_coverage", "database", database,
		"gen_seq", gen.Sequence, "digest", projectionDigestPrefix(gen.Digest), "graph_revision", gen.GraphRevision,
		"config_revision", configRevision, "cohort", cohortLabel(cohort),
		"state", string(previous) + "->" + string(next),
		"memories", counts.Memories, "embedded", counts.Embedded,
		"embedded_archived", counts.EmbeddedArchived, "missing", counts.Missing,
		"other_cohorts", entries, "legacy_unrecorded", counts.LegacyUnrecorded, "non_finite", counts.NonFinite,
		"entries", entries, "approx_bytes", int64(entries)*8 + 128,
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
func (p *IndexCoverage) diagnosticRead(database, freshness string, sampleLimit int, st *indexCoverageState, coveragePercent *float64) {
	if p == nil || p.log == nil {
		return
	}
	op := fmt.Sprintf("cov-%06x", p.nextOperation())
	args := []any{"module", string(seam.ModulePalaceIndexCoverage), "operation", "projection_read",
		"projection", "index_coverage", "database", database, "op", op, "freshness", freshness,
		"gen_seq", st.generation.Sequence, "digest", projectionDigestPrefix(st.generation.Digest),
		"embedded", st.counts.Embedded, "missing", st.counts.Missing, "sample_limit", sampleLimit, "outcome", "ok"}
	if coveragePercent != nil {
		args = append(args, "coverage_percent", *coveragePercent)
	}
	p.log.Info("palace projection_read", args...)
}
