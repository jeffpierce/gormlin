package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// beginEndpointClose prevents new attachments and choice admissions before
// taking a snapshot of the affected conversations. Concurrent close callers
// wait without holding live.mu and can abandon the wait on cancellation.
func beginEndpointClose(ctx context.Context, endpoint seam.SurfaceEndpoint) ([]seam.OpaqueID, chan struct{}, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		live.mu.Lock()
		saved := live.endpoints[endpoint.EndpointID]
		if saved == nil || saved.closed {
			live.mu.Unlock()
			return nil, nil, nil
		}
		if saved.closing {
			wait := saved.closeDone
			live.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}
		saved.closing = true
		saved.closeDone = make(chan struct{})
		done := saved.closeDone
		shards := make(map[uint32]seam.OpaqueID)
		for _, attachment := range live.attachments {
			if attachment.EndpointID == endpoint.EndpointID && !attachment.Closed {
				shards[choiceTransactionShard(attachment.ConversationID)] = attachment.ConversationID
			}
		}
		ids := make([]seam.OpaqueID, 0, len(shards))
		for _, id := range shards {
			ids = append(ids, id)
		}
		live.mu.Unlock()
		return ids, done, nil
	}
}

// finishEndpointClose publishes either completed closure or rollback of a
// cancelled wait and wakes any concurrent close caller.
func finishEndpointClose(endpoint seam.SurfaceEndpoint, done chan struct{}, closed bool) {
	live.mu.Lock()
	if saved := live.endpoints[endpoint.EndpointID]; saved != nil && saved.closeDone == done {
		if closed {
			clearEndpointWindowLocked(endpoint.EndpointID, saved)
		}
		saved.closing, saved.closed = false, closed
		saved.closeDone = nil
		close(done)
	}
	live.mu.Unlock()
}
