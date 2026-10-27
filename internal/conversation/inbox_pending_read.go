package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CapturePendingInboxInterrupt stamps the exact currently-pending batch with
// its captured operation target. Existing targets are immutable so a replay
// cannot retarget an item to a replacement operation.
func (s *Store) CapturePendingInboxInterrupt(ctx context.Context, coord seam.AttachmentCoordinate, target seam.OpaqueID) (seam.InboxInterruptCapture, error) {
	result := seam.InboxInterruptCapture{PendingItemIDs: []seam.OpaqueID{}, MatchedItemIDs: []seam.OpaqueID{}}
	if s == nil || coord.ConversationID == "" || coord.Endpoint.PrincipalID == "" || target == "" {
		return result, producerUnavailable("inbox_interrupt_scope")
	}
	if err := requireEndpointTx(ctx, nil, coord.Endpoint); err != nil {
		return result, err
	}
	if _, err := coordinateTx(ctx, nil, coord.ConversationID); err != nil {
		return result, err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.pendingOrdered(coord.ConversationID, coord.Endpoint.PrincipalID, false) {
		result.PendingItemIDs = append(result.PendingItemIDs, r.item.ItemID)
		switch existing := r.item.InterruptOperationID; {
		case existing == target:
			result.MatchedItemIDs = append(result.MatchedItemIDs, r.item.ItemID)
		case existing != "":
			result.SkippedPriorIntent++
		default:
			r.item.InterruptOperationID = target
			result.MatchedItemIDs = append(result.MatchedItemIDs, r.item.ItemID)
		}
	}
	s.log.Info("conversation.inbox.interrupt_target_captured", "module", "conversation",
		"conversation_id", coord.ConversationID, "target_operation_id", target,
		"pending_item_count", len(result.PendingItemIDs), "matched_item_count", len(result.MatchedItemIDs),
		"skipped_prior_intent", result.SkippedPriorIntent)
	return result, nil
}

// ListPendingInboxForConversation is a bounded host read used when a terminal
// producer must decide whether to join already queued input before admitting a
// goal continuation. It does not claim, reorder, or deliver inbox items.
func (s *Store) ListPendingInboxForConversation(_ context.Context, conversation, principal seam.OpaqueID) ([]seam.InboxItem, error) {
	if s == nil || conversation == "" || principal == "" {
		return nil, producerUnavailable("inbox_read_scope")
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	return itemsOf(f.pendingOrdered(conversation, principal, false)), nil
}
