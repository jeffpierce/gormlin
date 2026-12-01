package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// similarityCaptureCoverage reads canonical all-memory coverage against the
// exact held view used by similarity. A nil owner leaves composition's legacy
// coverage adapter responsible for the join.
func similarityCaptureCoverage(ctx context.Context, owner *IndexCoverage, view View, cohort VectorCohort, rev uint64) (*seam.PalaceScopedIndexCoverageReply, error) {
	if owner == nil {
		return nil, nil
	}
	if view == nil || !cohortComplete(cohort) {
		return nil, projectionUnavailable("Similarity coverage cannot qualify this snapshot.", CauseProjectionUnavailable)
	}
	receipt, err := owner.ReadScoped(ctx, view, cohort, rev, seam.PalaceArchiveAll, func(int64) bool { return true })
	if err != nil {
		return nil, err
	}
	gen := view.Generation()
	if receipt.Database != view.Database() || receipt.Generation.Sequence != gen.Sequence ||
		receipt.Generation.Digest == "" || receipt.Generation.Digest != gen.Digest ||
		receipt.Generation.GraphRevision != gen.GraphRevision || receipt.State != string(ProjectionReady) ||
		receipt.Scope != "eligible" || receipt.Archive != seam.PalaceArchiveAll ||
		receipt.ConfigRevision != rev || !receipt.CohortQualified || receipt.Embedded == nil ||
		receipt.EmbeddedArchived == nil || !sameEmbeddingModel(receipt.Cohort.Model, cohort.Model) ||
		receipt.Cohort.InputScheme != cohort.InputScheme ||
		receipt.Cohort.Dimensions != cohort.Dimensions {
		return nil, projectionUnavailable("Similarity coverage did not match the held snapshot.", "coverage_unqualified")
	}
	return &receipt, nil
}

// similarityWriteCapturedCoverage streams the owner's canonical scoped state
// before its callback returns, without a second converted cohort slice.
func similarityWriteCapturedCoverage(ctx context.Context, owner *IndexCoverage, view View, cohort VectorCohort, rev uint64, dir string) error {
	if owner == nil {
		return nil
	}
	if view == nil || !cohortComplete(cohort) {
		return projectionUnavailable("Similarity coverage cannot qualify this snapshot.", CauseProjectionUnavailable)
	}
	return owner.WithScoped(ctx, view, cohort, rev, seam.PalaceArchiveAll, func(int64) bool { return true }, func(st *indexCoverageState) error {
		gen := view.Generation()
		if st == nil || st.generation != gen || gen.Database != view.Database() || gen.Digest == "" ||
			st.state != ProjectionReady || st.builtUnder != (BuiltUnder{Cohort: cohort, ConfigRevision: rev}) {
			return projectionUnavailable("Similarity coverage did not match the held snapshot.", "coverage_unqualified")
		}
		return similarityWriteCoverageState(ctx, dir, st)
	})
}

// similarityApplyCoverage copies the coverage owner's qualified facts into the
// existing similarity wire shape. The stored receipt remains immutable.
func similarityApplyCoverage(reply *seam.PalaceSimilarityNeighborsReply, coverage *seam.PalaceScopedIndexCoverageReply) {
	if reply == nil || coverage == nil {
		return
	}
	embedded, archived, unrecorded := *coverage.Embedded, *coverage.EmbeddedArchived, coverage.LegacyUnrecorded
	reply.CohortMemories, reply.CohortArchived, reply.UnrecordedProvenance = &embedded, &archived, &unrecorded
	if len(coverage.OtherCohorts) > 0 {
		reply.OtherCohorts = make([]seam.PalaceSimilarityOtherCohort, len(coverage.OtherCohorts))
		for i, other := range coverage.OtherCohorts {
			reply.OtherCohorts[i] = seam.PalaceSimilarityOtherCohort{Model: other.Model, InputScheme: other.InputScheme,
				ModelDigest: other.ModelDigest, Dimensions: other.Dimensions, Memories: other.Memories, Archived: other.Archived}
		}
	}
	reply.CoverageStamp = &seam.PalaceSimilarityCoverageStamp{Generation: coverage.Generation, Cohort: coverage.Cohort,
		ConfigRevision: coverage.ConfigRevision, State: coverage.State, BuiltAt: coverage.BuiltAt}
}
