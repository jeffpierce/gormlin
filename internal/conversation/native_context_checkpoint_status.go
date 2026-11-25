package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadNativeContextCheckpointStatus answers the newest native compaction
// confirmation of the conversation: live.checkpoints is append order, so the
// last match is the newest (order, not record times). The bridge resolves the
// window's attachment before it asks; a read here guards nothing.
func (s *Store) ReadNativeContextCheckpointStatus(_ context.Context, coord seam.AttachmentCoordinate) (*seam.NativeContextCheckpointStatus, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	var latest *seam.NativeContextCheckpoint
	for i := range live.checkpoints {
		if c := &live.checkpoints[i]; c.ConversationID == coord.ConversationID {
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
