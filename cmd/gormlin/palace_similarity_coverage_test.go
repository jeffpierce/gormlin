package main

// palace_similarity_coverage_test.go — Gormlin-native; nothing ported. A NAMED SPLIT of
// palace_similarity_backup_test.go at the decorator boundary, for the 300-line
// file limit, matching the production split (palace_similarity_coverage.go). Same header as
// that file; the stubs are shared from it.
//
// It carries TRAP 2 in full: the four cohort-coverage fields come from the
// index-coverage projection, the coverage read matches the similarity read's database
// and freshness, a coverage refusal refuses the whole read rather than rendering zeros,
// and stats reads no coverage at all.

import (
	"context"
	"errors"
	"testing"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// THE COVERAGE FIELDS, filled from the index-coverage projection rather than left at
// the seam's documented zeros. This is the 2e verdict's "cohort_* fields hardcoded 0"
// turned into an assertion, at the exact seam that fills them.
func TestCoverageReaderFillsTheFourCohortFieldsFromTheProjection(t *testing.T) {
	// Counts attach only when both reads name one snapshot: the same generation,
	// cohort and configuration revision, each in a completed state.
	inner := &stubSimilarityService{reply: seam.PalaceSimilarityNeighborsReply{
		Database: "prime", State: "ready", Total: 3, Returned: 1,
		Generation:     seam.PalaceSimilarityGeneration{Sequence: 12, Digest: "sha256:aa11", GraphRevision: 5},
		Cohort:         seam.PalaceSimilarityCohort{Model: "nomic", InputScheme: "subject+content", ModelDigest: "sha256:cc33", Dimensions: 768},
		ConfigRevision: 4,
		Records:        []seam.PalaceSimilarityRecord{{TargetID: 8, Score: 0.94, Rank: 1}}}}
	// Archived and EmbeddedArchived are DIFFERENT NUMBERS on purpose: 4 rows archived
	// across the whole snapshot, 2 of them inside the pinned cohort. cohort_archived
	// must be the cohort-scoped one. Before index_coverage.go counted the archived
	// flag in its pinned EachVector pass this field carried the snapshot-wide 4 and
	// said so as a recorded divergence; distinct values are what makes the fix
	// falsifiable rather than a rename.
	coverage := &stubCoverageService{reply: seam.PalaceIndexCoverageReply{
		Database: "prime", State: "ready",
		Generation:     seam.PalaceIndexCoverageGeneration{Sequence: 12, Digest: "sha256:aa11", GraphRevision: 5},
		Cohort:         seam.PalaceIndexCoverageCohort{Model: "nomic", InputScheme: "subject+content", ModelDigest: "sha256:cc33", Dimensions: 768},
		ConfigRevision: 4,
		Memories:       130, Archived: 4, EmbeddedArchived: 2,
		Embedded: 113, LegacyUnrecorded: 6,
		OtherCohorts: []seam.PalaceIndexCoverageOtherCohort{{
			PalaceIndexCoverageCohort: seam.PalaceIndexCoverageCohort{Model: "mxbai",
				InputScheme: "subject+content", ModelDigest: "sha256:bb22", Dimensions: 1024},
			Memories: 9, Archived: 1}}}}
	reader := &similarityCoverageReader{inner: inner, coverage: coverage}

	reply, err := reader.SimilarityNeighbors(context.Background(),
		seam.PalaceSimilarityNeighborsRequest{Database: "prime", MemoryID: 7,
			Freshness: seam.PalaceSimilarityFreshnessCurrent})
	if err != nil {
		t.Fatalf("the decorated read refused: %v", err)
	}
	if reply.CohortMemories == nil || *reply.CohortMemories != 113 {
		t.Errorf("cohort_memories = %v, want coverage's Embedded 113", reply.CohortMemories)
	}
	if reply.CohortArchived == nil || *reply.CohortArchived != 2 {
		t.Errorf("cohort_archived = %v, want coverage's cohort-scoped EmbeddedArchived 2 "+
			"(not its snapshot-wide Archived 4)", reply.CohortArchived)
	}
	if reply.UnrecordedProvenance == nil || *reply.UnrecordedProvenance != 6 {
		t.Errorf("unrecorded_provenance = %v, want coverage's LegacyUnrecorded 6", reply.UnrecordedProvenance)
	}
	if len(reply.OtherCohorts) != 1 || reply.OtherCohorts[0].Model != "mxbai" ||
		reply.OtherCohorts[0].ModelDigest != "sha256:bb22" || reply.OtherCohorts[0].Dimensions != 1024 ||
		reply.OtherCohorts[0].Memories != 9 || reply.OtherCohorts[0].Archived != 1 {
		t.Errorf("other_cohorts did not copy coverage's rows field for field: %+v", reply.OtherCohorts)
	}
	// The projection's own half of the reply is untouched.
	if reply.Total != 3 || reply.Returned != 1 || len(reply.Records) != 1 || reply.State != "ready" {
		t.Errorf("the decorator altered the projection's own reply: %+v", reply)
	}
	// One coverage read, at the SAME freshness and against the SAME database, so the two
	// halves of a reply describe one snapshot.
	if len(coverage.in) != 1 || coverage.in[0].Database != "prime" ||
		coverage.in[0].Freshness != string(palacestore.FreshnessCurrent) {
		t.Fatalf("the coverage read did not match the similarity read: %+v", coverage.in)
	}
	// A stamped similarity read asks coverage for stamped, and never for an empty
	// freshness, which coverage would refuse as an invalid request.
	if _, err := reader.SimilarityNeighbors(context.Background(),
		seam.PalaceSimilarityNeighborsRequest{Database: "prime", MemoryID: 7}); err != nil {
		t.Fatalf("a stamped read refused: %v", err)
	}
	if coverage.in[1].Freshness != string(palacestore.FreshnessStamped) {
		t.Fatalf("an absent freshness reached coverage as %q, want stamped", coverage.in[1].Freshness)
	}
}

// TRAP 2: a coverage refusal refuses the whole read rather than rendering zeros, and it
// carries the coverage projection's own typed code so an operator sees which read
// failed.
func TestCoverageRefusalRefusesTheReadRatherThanRenderingZeros(t *testing.T) {
	inner := &stubSimilarityService{reply: seam.PalaceSimilarityNeighborsReply{
		Database: "prime", State: "ready", Total: 3, Returned: 1}}
	want := seam.TypedError{Code: seam.CodeRouteUnavailable,
		Message:         "The named Palace database is unavailable.",
		UnderlyingCause: seam.UnderlyingCause{Source: "palace.index", Type: "projection_unavailable"}}
	reader := &similarityCoverageReader{inner: inner, coverage: &stubCoverageService{fail: want}}

	reply, err := reader.SimilarityNeighbors(context.Background(),
		seam.PalaceSimilarityNeighborsRequest{Database: "prime", MemoryID: 7})
	if err == nil {
		t.Fatalf("a failed coverage read was rendered as a reply with zeroed counts: %+v", reply)
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeRouteUnavailable {
		t.Fatalf("the refusal lost the coverage projection's own typed code: %#v", err)
	}
	if reply.Total != 0 || reply.Database != "" {
		t.Fatalf("a refused read still returned a partial body: %+v", reply)
	}
}

// Stats passes through untouched: its reply carries no cohort-coverage fields, so a
// coverage read there would be a read nothing consumes.
func TestCoverageReaderPassesStatsThroughWithoutReadingCoverage(t *testing.T) {
	inner := &stubSimilarityService{stats: seam.PalaceSimilarityStatsReply{
		Database: "prime", State: "ready", Sources: 40, Records: 118}}
	coverage := &stubCoverageService{}
	reader := &similarityCoverageReader{inner: inner, coverage: coverage}
	reply, err := reader.SimilarityStats(context.Background(),
		seam.PalaceSimilarityStatsRequest{Database: "prime"})
	if err != nil {
		t.Fatalf("stats refused: %v", err)
	}
	if reply.Sources != 40 || reply.Records != 118 {
		t.Fatalf("the decorator altered the stats reply: %+v", reply)
	}
	if len(coverage.in) != 0 {
		t.Fatalf("stats read coverage %d time(s); it consumes none of it", len(coverage.in))
	}
}
