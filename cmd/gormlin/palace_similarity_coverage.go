package main

// palace_similarity_coverage.go — W-native; no quarry provenance. A NAMED SPLIT of
// palace_similarity.go at the decorator boundary, for CLAUDE.md's 300-line bound.
// Same header as that file; this is its "THE COVERAGE FIELDS" section in full.
//
// palace-similarity.v1.md, Wire shape: "The cohort-coverage fields —
// cohort_memories, cohort_archived, other_cohorts and unrecorded_provenance — are
// palace-index-coverage.v1.md's counts, read from that projection and reported here
// rather than counted a second time, so Admin cannot show two different coverage
// numbers for one snapshot."
//
// internal/palace's similarity service leaves all four zero and says so in its own
// DIVERGENCE note (internal/palace/similarity_service.go:15-22), because the
// coverage projection had not landed when it was written. It has landed. Filling
// them belongs HERE rather than there for the same reason
// palace_maintenance.go's indexCoverageReader lives in cmd/gormlin: "the source is
// the real Store, and the coverage service is the SAME instance palace_index's
// `coverage` action and the bridge query answer from" is a composition decision, and
// internal/palace reading another projection inside a service call would be the
// second count the contract's sentence exists to forbid.
//
// The decorator holds no state and caches nothing: one coverage read per neighbors
// call, at the caller's own freshness.

import (
	"context"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// similarityCoverageReader fills the four cohort-coverage fields of a neighbors
// reply from the index-coverage projection. See "THE COVERAGE FIELDS" in the file
// header. It is a read-through decorator: it holds no state, caches nothing, and
// passes stats straight through because PalaceSimilarityStatsReply carries no
// coverage fields.
type similarityCoverageReader struct {
	inner    seam.PalaceSimilarityService
	coverage seam.PalaceIndexCoverageService
}

var _ seam.PalaceSimilarityService = (*similarityCoverageReader)(nil)

// SimilarityNeighbors answers from the real projection and then fills the coverage
// fields from one coverage read at the SAME freshness the caller asked similarity
// for, so the two halves of a reply describe one snapshot rather than two.
//
// A COVERAGE REFUSAL REFUSES THE WHOLE READ, and that is the point rather than an
// oversight: the four fields are how the contract keeps "an empty compatible cohort
// is an honest incomplete index" distinguishable from "nothing is similar", and
// there is no wire value for "these counts could not be read" — every one of them
// is a plain int whose zero already means a real count. Serving zeros would assert
// an unobserved state. The refusal carries the coverage projection's own typed code
// and cause, so an operator sees which read failed.
func (s *similarityCoverageReader) SimilarityNeighbors(ctx context.Context,
	in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	reply, err := s.inner.SimilarityNeighbors(ctx, in)
	if err != nil {
		return seam.PalaceSimilarityNeighborsReply{}, err
	}
	coverage, err := s.coverage.ReadIndexCoverage(ctx, seam.PalaceIndexCoverageQuery{
		Database: in.Database, Freshness: similarityCoverageFreshness(in.Freshness)})
	if err != nil {
		return seam.PalaceSimilarityNeighborsReply{}, err
	}
	reply.CohortMemories = coverage.Embedded
	// DIVERGENCE CLOSED 2026-09-22. This field used to carry coverage's SNAPSHOT-WIDE
	// archived count, because the coverage projection's pinned EachVector pass
	// received the archived flag and discarded it, and leaving the field 0 would have
	// asserted that nothing in the cohort is archived. index_coverage.go now counts
	// the archived subset of the pinned cohort in that same pass and publishes it as
	// PalaceIndexCoverageReply.EmbeddedArchived, which is exactly what
	// palace-similarity.v1.md's Wire shape means by cohort_archived — so this is once
	// again a straight read of the coverage projection's own number, with no second
	// count and no substitution.
	reply.CohortArchived = coverage.EmbeddedArchived
	reply.UnrecordedProvenance = coverage.LegacyUnrecorded
	reply.OtherCohorts = similarityOtherCohorts(coverage.OtherCohorts)
	return reply, nil
}

// SimilarityStats passes through unchanged: PalaceSimilarityStatsReply carries no
// cohort-coverage fields, so a coverage read here would be a read nothing consumes.
func (s *similarityCoverageReader) SimilarityStats(ctx context.Context,
	in seam.PalaceSimilarityStatsRequest) (seam.PalaceSimilarityStatsReply, error) {
	return s.inner.SimilarityStats(ctx, in)
}

// similarityCoverageFreshness maps similarity's freshness onto coverage's, so
// `current` on a neighbors read rebuilds the coverage counts too instead of pairing
// a fresh neighborhood with a stale count. An empty or unknown value takes
// coverage's own default spelling of stamped rather than being passed through, which
// would reach coverage's "invalid request" refusal.
func similarityCoverageFreshness(in seam.PalaceSimilarityFreshness) string {
	if in == seam.PalaceSimilarityFreshnessCurrent {
		return string(palacestore.FreshnessCurrent)
	}
	return string(palacestore.FreshnessStamped)
}

// similarityOtherCohorts copies coverage's per-cohort populations into the
// similarity wire shape. The two structs carry the same five facts under two
// declarations (neither of which is this file's to merge), so this is a field-for-
// field copy with no value altered and no cohort dropped or reordered — coverage
// already sorted them deterministically.
func similarityOtherCohorts(in []seam.PalaceIndexCoverageOtherCohort) []seam.PalaceSimilarityOtherCohort {
	if len(in) == 0 {
		return nil
	}
	out := make([]seam.PalaceSimilarityOtherCohort, 0, len(in))
	for _, cohort := range in {
		out = append(out, seam.PalaceSimilarityOtherCohort{
			Model: cohort.Model, InputScheme: cohort.InputScheme, ModelDigest: cohort.ModelDigest,
			Dimensions: cohort.Dimensions, Memories: cohort.Memories, Archived: cohort.Archived})
	}
	return out
}
