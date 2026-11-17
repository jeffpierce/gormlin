package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PrepareInboxSteer hands one waiting item to the running operation so its
// text can be given to the provider's running turn now. It succeeds only for
// an item that is still waiting and owned by nobody. The caller settles it
// with FinishInbox for the same operation: delivered when the provider took
// the text, back to waiting when it did not.
func (s *Store) PrepareInboxSteer(ctx context.Context, conversation, operation, item seam.OpaqueID) (bool, error) {
	if conversation == "" || operation == "" || item == "" {
		return false, nil
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rolloverFences[conversation] != "" || f.inboxStartHolds[conversation] != nil {
		return false, nil
	}
	r := f.inbox[item]
	if r == nil || r.item.ConversationID != conversation || r.item.State != seam.InboxStatePending ||
		r.claim != nil || r.start != nil || r.rehome != nil {
		return false, nil
	}
	f.prepareInboxItemsLocked(ctx, []seam.InboxItem{r.item}, operation, "tool_round", 1)
	s.log.Info("conversation.inbox.prepared", "module", "conversation", "conversation_id", conversation,
		"operation_id", operation, "boundary", "running_turn", "item_count", 1)
	return true, nil
}
