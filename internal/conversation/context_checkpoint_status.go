package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadContextCheckpointStatus(ctx context.Context, coord seam.AttachmentCoordinate) (*seam.ContextCheckpointStatus, error) {
	if _, err := validateAttachmentTx(ctx, coord.AttachmentID); err != nil {
		return nil, err
	}
	latest := hub.checkpointsOf(coord.ConversationID, int(^uint(0)>>1))
	if len(latest) == 0 {
		return nil, nil
	}
	cp := latest[0]
	return &seam.ContextCheckpointStatus{ID: cp.ID, CoveredGeneration: cp.CoveredGeneration,
		CoveredWorkingSequence: cp.CoveredWorkingSequence, EstimatedTokensBefore: cp.EstimatedTokensBefore,
		EstimatedTokensAfter: cp.EstimatedTokensAfter, CreatedAt: cp.CreatedAt}, nil
}
