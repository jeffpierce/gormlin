package main

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:521(b) — when coverage counts are omitted because the coverage
// observation names another generation, the reply must not still carry that
// other generation's coverage_stamp (the seam says the stamp must match).
func TestOmittedCoverageCountsDropTheMismatchedStamp(t *testing.T) {
	inner := &stubSimilarityService{reply: seam.PalaceSimilarityNeighborsReply{
		Database: "prime", State: "ready", Total: 1, Returned: 1,
		Generation:     seam.PalaceSimilarityGeneration{Sequence: 12, Digest: "sha256:aa11", GraphRevision: 5},
		Cohort:         seam.PalaceSimilarityCohort{Model: "nomic", InputScheme: "subject+content", ModelDigest: "sha256:cc33", Dimensions: 768},
		ConfigRevision: 4}}
	coverage := &stubCoverageService{reply: seam.PalaceIndexCoverageReply{
		Database: "prime", State: "ready",
		Generation:     seam.PalaceIndexCoverageGeneration{Sequence: 13, Digest: "sha256:bb22", GraphRevision: 5},
		Cohort:         seam.PalaceIndexCoverageCohort{Model: "nomic", InputScheme: "subject+content", ModelDigest: "sha256:cc33", Dimensions: 768},
		ConfigRevision: 4, Embedded: 9}}
	reader := &similarityCoverageReader{inner: inner, coverage: coverage}
	reply, err := reader.SimilarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{
		Database: "prime", MemoryID: 7, Freshness: seam.PalaceSimilarityFreshnessCurrent})
	if err != nil {
		t.Fatalf("read refused: %v", err)
	}
	if reply.CoverageUnavailable == nil || reply.CohortMemories != nil {
		t.Fatalf("mismatch did not omit counts: %+v", reply)
	}
	if reply.CoverageStamp != nil {
		t.Fatalf("omitted-count reply still carries coverage_stamp generation %+v while its own generation is %+v",
			reply.CoverageStamp.Generation, reply.Generation)
	}
}
