package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetIndexCoverage wires recall to the shared coverage owner at composition
// time, before the service is exposed to callers. A nil owner disables reads.
func (s *RecallService) SetIndexCoverage(owner *IndexCoverage) {
	if s != nil {
		s.coverage = owner
	}
}

func (s *RecallService) recallCoverage(ctx context.Context, local recallLocal, cohort VectorCohort, profile seam.PalaceEmbeddingProfile, archive seam.PalaceArchive) (seam.PalaceRecallCoverage, error) {
	if s.coverage == nil {
		return seam.PalaceRecallCoverage{}, projectionUnavailable("The Palace scoped coverage owner is unavailable.", CauseProjectionUnavailable)
	}
	receipt, err := s.coverage.ReadScoped(ctx, local.view, cohort, profile.ConfigRevision, archive, func(id int64) bool {
		_, eligible := local.pool[id]
		return eligible
	})
	if err != nil {
		return seam.PalaceRecallCoverage{}, err
	}
	incompatible := receipt.LegacyUnrecorded + receipt.NonFinite
	for _, other := range receipt.OtherCohorts {
		incompatible += other.Memories
	}
	out := seam.PalaceRecallCoverage{
		Projection: &receipt,
		Generation: seam.PalaceRecallGeneration{Database: receipt.Database, Sequence: receipt.Generation.Sequence, Digest: receipt.Generation.Digest},
		Profile:    profile, Archive: archive, Eligible: receipt.Memories,
		Missing: receipt.Missing, CohortReady: cohortComplete(cohort),
	}
	if out.CohortReady {
		out.Embedded, out.Incompatible = receipt.Embedded, &incompatible
	}
	return out, nil
}
