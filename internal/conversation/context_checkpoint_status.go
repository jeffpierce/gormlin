package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/contextsummary"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadContextCheckpointStatus(ctx context.Context, coord seam.AttachmentCoordinate) (*seam.ContextCheckpointStatus, error) {
	if _, err := validateAttachment(ctx, coord.AttachmentID); err != nil {
		return nil, err
	}
	cp, err := latestSavedCheckpoint(ctx, s.homes, s.log, coord.ConversationID, int(^uint(0)>>1))
	if err != nil {
		return nil, err
	}
	if cp == nil {
		return nil, nil
	}
	compat := contextsummary.Read(cp.Method, cp.Summary)
	return &seam.ContextCheckpointStatus{Compatibility: compat.Status, CompatibilityCause: compat.Cause, ID: cp.ID, CoveredGeneration: cp.CoveredGeneration,
		CoveredWorkingSequence: cp.CoveredWorkingSequence, EstimatedTokensBefore: cp.EstimatedTokensBefore,
		EstimatedTokensAfter: cp.EstimatedTokensAfter, CreatedAt: cp.CreatedAt}, nil
}
