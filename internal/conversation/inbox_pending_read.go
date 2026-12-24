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
	if s == nil || coord.ConversationID == "" || target == "" {
		return result, producerUnavailable("inbox_interrupt_scope")
	}
	if _, err := readCoordinate(ctx, coord.ConversationID); err != nil {
		return result, err
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.checkInboxRehome(coord.ConversationID); err != nil {
		return result, err
	}
	s.releaseStuckInboxClaimsLocked(ctx, f, coord.ConversationID)
	for _, r := range f.pendingOrdered(coord.ConversationID) {
		result.PendingItemIDs = append(result.PendingItemIDs, r.item.ItemID)
		if r.mutating {
			continue
		}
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
// goal continuation. It does not claim, reorder, or deliver inbox items. An
// item that waits for another request starts no turn, so there is nothing of
// it to join and it is left out.
func (s *Store) ListPendingInboxForConversation(ctx context.Context, conversation, _ seam.OpaqueID) ([]seam.InboxItem, error) {
	if s == nil || conversation == "" {
		return nil, producerUnavailable("inbox_read_scope")
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.checkInboxRehome(conversation); err != nil {
		return nil, err
	}
	s.releaseStuckInboxClaimsLocked(ctx, f, conversation)
	// A Send-now message still being written counts: the goal runtime asks this
	// while settling the turn that message cancelled.
	var items []seam.InboxItem
	for _, item := range itemsOf(f.pendingOrdered(conversation)) {
		if !item.WaitsForRequest() {
			items = append(items, item)
		}
	}
	return append(items, f.appendingInterruptItems(conversation)...), nil
}
