package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadNativeContextCheckpointStatus(ctx context.Context, coord seam.AttachmentCoordinate) (*seam.NativeContextCheckpointStatus, error) {
	if _, err := validateAttachmentTx(ctx, coord.AttachmentID); err != nil {
		return nil, err
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	var latest *seam.NativeContextCheckpoint
	for i := range live.checkpoints {
		c := &live.checkpoints[i]
		if c.ConversationID == coord.ConversationID && (latest == nil || !c.CreatedAt.Before(latest.CreatedAt)) {
			latest = c
		}
	}
	if latest == nil {
		return nil, nil
	}
	return &seam.NativeContextCheckpointStatus{ID: latest.ID, Generation: latest.Generation,
		ProviderSessionID: latest.Observation.Session.ProviderSessionID, ProviderTurnID: latest.Observation.Session.ProviderTurnID,
		ItemID: latest.Observation.ItemID, ObservedAt: latest.Observation.ObservedAt}, nil
}
