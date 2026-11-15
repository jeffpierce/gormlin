package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.ContextCheckpointProjectionReader = (*Store)(nil)

// ReadContextCheckpointProjection is read-only: it cannot admit a dispatch or
// save a checkpoint. Its caller must also fence the operation/configuration
// state owned by the message authority.
func (s *Store) ReadContextCheckpointProjection(ctx context.Context, target seam.ConversationCoordinate) (*seam.ContextCheckpoint, error) {
	unavailable := func(reason seam.ContextRequestEstimateReason) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return seam.ContextRequestEstimateUnavailableError{Reason: reason}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil || s.homes == nil || !boundedIdentity(string(target.ConversationID), 512) ||
		!boundedIdentity(string(target.HeadID), 512) || !boundedIdentity(string(target.StandingAgentID), 512) || target.Generation < 0 {
		return nil, unavailable(seam.ContextEstimateTargetUnavailable)
	}
	current, err := s.ReadConversationCoordinate(ctx, target.ConversationID)
	if err != nil {
		return nil, unavailable(seam.ContextEstimateCheckpointUnavailable)
	}
	if current != target {
		return nil, unavailable(seam.ContextEstimateCoordinateChanged)
	}
	checkpoint, err := s.selectContextCheckpoint(ctx, current, target.Generation, "")
	if err != nil {
		return nil, unavailable(seam.ContextEstimateCheckpointUnavailable)
	}
	confirmed, err := s.ReadConversationCoordinate(ctx, target.ConversationID)
	if cause := ctx.Err(); cause != nil {
		return nil, cause
	}
	if err != nil || confirmed != target {
		return nil, unavailable(seam.ContextEstimateCoordinateChanged)
	}
	return checkpoint, nil
}
