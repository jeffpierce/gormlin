package main

// palace_similarity_coverage.go — Gormlin-native; nothing ported. A NAMED SPLIT of
// palace_similarity.go at the decorator boundary, for the 300-line file limit.
// Same header as that file; this is its "THE COVERAGE FIELDS" section in full.
//
// The similarity wire shape: the cohort-coverage fields —
// cohort_memories, cohort_archived, other_cohorts and unrecorded_provenance — are
// the index-coverage counts, read from that projection and reported here
// rather than counted a second time, so Admin cannot show two different coverage
// numbers for one snapshot.
//
// When composition supplies the concrete coverage owner, similarity can attach
// its canonical result from the exact held view. Otherwise this decorator joins
// the independently supplied service by matching stamps. It caches nothing and
// never computes a second set of coverage counts.

import (
	"context"
	"log/slog"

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
	log      *slog.Logger
}

var _ seam.PalaceSimilarityService = (*similarityCoverageReader)(nil)

// SimilarityNeighbors is the operator-facing read: the bridge route and the
// palace_similarity tool both call this method on the one service
// composePalaceSimilarity installs. It wraps the whole decorated body in the
// exported palacestore.ObserveSimilarityNeighbors, so ONE operator read writes
// ONE palace.similarity.neighbors event naming the FINAL decorated reply or
// refusal, however many inner service reads the stamp join needed — each of
// those increments service_reads on that same event
// (internal/palace/similarity_service_unit.go). Without this wrapper the inner
// service owned the unit, so a stamped->current retry wrote one event per
// attempt and a coverage refusal wrote no event for the read the operator got.
func (s *similarityCoverageReader) SimilarityNeighbors(ctx context.Context,
	in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	return palacestore.ObserveSimilarityNeighbors(ctx, s.log, in,
		func(ctx context.Context) (seam.PalaceSimilarityNeighborsReply, error) {
			return s.neighborsWithCoverage(ctx, in)
		})
}

// neighborsWithCoverage attaches counts only when independent observations agree
// on database, generation, cohort and configuration revision. A stamped
// mismatch retries both observations as current. Generation races retry while
// observations advance; a repeated mismatch refuses rather than spinning.
//
// A COVERAGE REFUSAL REFUSES THE WHOLE READ, and that is the point rather than an
// oversight: the four fields are how the contract keeps "an empty compatible cohort
// is an honest incomplete index" distinguishable from "nothing is similar", and
// there is no wire value for "these counts could not be read" — every one of them
// is a plain int whose zero already means a real count. Serving zeros would assert
// an unobserved state. The refusal carries the coverage projection's own typed code
// and cause, so an operator sees which read failed.
func (s *similarityCoverageReader) neighborsWithCoverage(ctx context.Context,
	in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	var reply seam.PalaceSimilarityNeighborsReply
	var coverage seam.PalaceIndexCoverageReply
	request := in
	var previous similarityCoverageObservation
	havePrevious := false
	for attempts := 1; ; attempts++ {
		if err := ctx.Err(); err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		var err error
		reply, err = s.inner.SimilarityNeighbors(ctx, request)
		if err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		if err := ctx.Err(); err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		if reply.CoverageStamp != nil {
			stamp := reply.CoverageStamp
			attached := seam.PalaceIndexCoverageReply{Database: reply.Database, Generation: stamp.Generation,
				Cohort: stamp.Cohort, ConfigRevision: stamp.ConfigRevision, State: stamp.State}
			pinUsable := request.Freshness != seam.PalaceSimilarityFreshnessCurrent ||
				(stamp.PinStatus != "unverified" && stamp.PinStatus != "different")
			if pinUsable && similarityCoverageMatches(reply, attached) {
				return reply, nil
			}
			if request.Freshness != seam.PalaceSimilarityFreshnessCurrent {
				request.Freshness = seam.PalaceSimilarityFreshnessCurrent
				s.logCoverageReread(in.Database, attempts, "retrying with current similarity read")
				continue
			}
			// Keep the neighborhood and stamp, but do not present counts from a
			// coverage observation that describes another snapshot.
			s.logCoverageReread(in.Database, attempts, "returned neighbors without coverage counts")
			s.logCoverageMismatch(in.Database, reply, attached, attempts)
			return omitSimilarityCoverageCounts(reply), nil
		}
		if s.coverage == nil {
			return seam.PalaceSimilarityNeighborsReply{}, similarityCoverageUnavailable("coverage_unwired")
		}
		coverage, err = s.coverage.ReadIndexCoverage(ctx, seam.PalaceIndexCoverageQuery{
			Database: request.Database, Freshness: similarityCoverageFreshness(request.Freshness)})
		if err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		if err := ctx.Err(); err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		pinUsable := request.Freshness != seam.PalaceSimilarityFreshnessCurrent ||
			(coverage.PinStatus != "unverified" && coverage.PinStatus != "different")
		if pinUsable && similarityCoverageMatches(reply, coverage) {
			return attachSimilarityCoverage(reply, coverage), nil
		}
		if request.Freshness != seam.PalaceSimilarityFreshnessCurrent {
			request.Freshness = seam.PalaceSimilarityFreshnessCurrent
			s.logCoverageReread(in.Database, attempts, "retrying with current similarity and coverage reads")
			continue
		}
		observation := similarityCoverageObservation{
			simDatabase: reply.Database, simGeneration: reply.Generation, simCohort: reply.Cohort,
			simRevision: reply.ConfigRevision, simState: reply.State,
			coverageDatabase: coverage.Database, coverageGeneration: coverage.Generation, coverageCohort: coverage.Cohort,
			coverageRevision: coverage.ConfigRevision, coverageState: coverage.State, pinStatus: coverage.PinStatus,
		}
		// A current dependency refusal or unusable pin is not evidence of a
		// generation race. Neither is an identical mismatch on the next read.
		if attempts >= 2 || !pinUsable || !coverageCompleted(reply.State) || !coverageCompleted(coverage.State) ||
			(havePrevious && observation == previous) {
			s.logCoverageReread(in.Database, attempts, "returned neighbors without coverage counts")
			s.logCoverageMismatch(in.Database, reply, coverage, attempts)
			return omitSimilarityCoverageCounts(attachSimilarityCoverage(reply, coverage)), nil
		}
		previous, havePrevious = observation, true
	}
}

type similarityCoverageObservation struct {
	simDatabase        string
	simGeneration      seam.PalaceSimilarityGeneration
	simCohort          seam.PalaceSimilarityCohort
	simRevision        uint64
	simState           string
	coverageDatabase   string
	coverageGeneration seam.PalaceIndexCoverageGeneration
	coverageCohort     seam.PalaceIndexCoverageCohort
	coverageRevision   uint64
	coverageState      string
	pinStatus          string
}

func attachSimilarityCoverage(reply seam.PalaceSimilarityNeighborsReply, coverage seam.PalaceIndexCoverageReply) seam.PalaceSimilarityNeighborsReply {
	memories, archived, unrecorded := coverage.Embedded, coverage.EmbeddedArchived, coverage.LegacyUnrecorded
	reply.CohortMemories = &memories
	// DIVERGENCE CLOSED 2026-09-22. This field used to carry coverage's SNAPSHOT-WIDE
	// archived count, because the coverage projection's pinned EachVector pass
	// received the archived flag and discarded it, and leaving the field 0 would have
	// asserted that nothing in the cohort is archived. index_coverage.go now counts
	// the archived subset of the pinned cohort in that same pass and publishes it as
	// PalaceIndexCoverageReply.EmbeddedArchived, which is exactly what
	// the similarity wire shape means by cohort_archived — so this is once
	// again a straight read of the coverage projection's own number, with no second
	// count and no substitution.
	reply.CohortArchived = &archived
	reply.UnrecordedProvenance = &unrecorded
	reply.OtherCohorts = similarityOtherCohorts(coverage.OtherCohorts)
	reply.CoverageStamp = &seam.PalaceSimilarityCoverageStamp{Generation: coverage.Generation, Cohort: coverage.Cohort,
		ConfigRevision: coverage.ConfigRevision, State: coverage.State, BuiltAt: coverage.BuiltAt,
		PinStatus: coverage.PinStatus, PinCause: coverage.PinCause}
	return reply
}

func omitSimilarityCoverageCounts(reply seam.PalaceSimilarityNeighborsReply) seam.PalaceSimilarityNeighborsReply {
	reply.CohortMemories, reply.CohortArchived = nil, nil
	reply.OtherCohorts, reply.UnrecordedProvenance = nil, nil
	reply.CoverageUnavailable = &seam.PalaceSimilarityCoverageUnavailable{
		Note: "coverage counts unavailable", Cause: "coverage_stamp_mismatch",
	}
	return reply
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
