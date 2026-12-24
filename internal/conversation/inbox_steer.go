package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PrepareInboxSteer hands one waiting item to the running operation so its
// text can be given to the provider's running turn now. It succeeds only for
// an item that is still waiting and owned by nobody, and returns the item as
// claimed: that content is what to send, whatever an earlier read showed. The
// caller settles it with FinishInbox for the same operation: delivered when
// the provider took the text, back to waiting when it did not.
func (s *Store) PrepareInboxSteer(ctx context.Context, conversation, operation, item seam.OpaqueID) (seam.InboxItem, bool, error) {
	if conversation == "" || operation == "" || item == "" {
		return seam.InboxItem{}, false, nil
	}
	s.awaitInboxRestore(ctx)
	_, origin, _ := readAcceptedDispatch(ctx, operation)
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rolloverFences[conversation] != "" {
		return seam.InboxItem{}, false, nil
	}
	r := f.inbox[item]
	if r == nil || r.item.ConversationID != conversation || r.item.State != seam.InboxStatePending ||
		r.mutating || r.claim != nil || r.rehome != nil {
		return seam.InboxItem{}, false, nil
	}
	items := f.withoutNextTurnSteers([]seam.InboxItem{r.item}, operation, taskOriginOf(origin))
	if len(items) == 0 {
		return seam.InboxItem{}, false, nil
	}
	claim, err := s.beginInboxClaimLocked(ctx, f, items, operation, "tool_round", 1)
	if err != nil {
		return seam.InboxItem{}, false, err
	}
	f.prepareInboxItemsLocked(ctx, items, operation, "tool_round", 1)
	s.finishInboxClaimLocked(ctx, f, claim)
	s.log.Info("conversation.inbox.prepared", "module", "conversation", "conversation_id", conversation,
		"operation_id", operation, "boundary", "running_turn", "item_count", 1)
	return r.item, true, nil
}
