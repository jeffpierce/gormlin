package message

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.UsageContextCheckpointReader = (*Authority)(nil)

// LatestContextCheckpoint returns the saved summary the next request on this
// conversation's current head would start from, or nil when there is none
// (the store already passes over summaries it cannot use). The Chat meter compares its time with the last
// counted request: a count from before it describes the compacted-away prompt.
func (a *Authority) LatestContextCheckpoint(ctx context.Context, conversationID seam.OpaqueID) (*seam.ContextCheckpoint, error) {
	coordinates, ok := a.store.(seam.ConversationCoordinateReader)
	reader, supported := a.store.(seam.ContextCheckpointProjectionReader)
	if !ok || !supported {
		return nil, nil // this store keeps no summaries: nothing can predate one
	}
	conversation, err := coordinates.ReadConversationCoordinate(ctx, conversationID)
	if err != nil {
		return nil, fmt.Errorf("read conversation coordinate: %w", err)
	}
	checkpoint, err := reader.ReadContextCheckpointProjection(ctx, conversation)
	if err != nil {
		return nil, fmt.Errorf("read saved context summary: %w", err)
	}
	return checkpoint, nil
}
