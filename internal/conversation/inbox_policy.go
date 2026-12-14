package conversation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// pendingInbox lists the pending batch of one conversation. The goal source
// policy runs outside the state lock because it may call back into the store.
func (s *Store) pendingInbox(ctx context.Context, conversationID seam.OpaqueID, boundaryOnly bool) ([]seam.InboxItem, bool, error) {
	return s.qualifyPendingInbox(ctx, conversationID, boundaryOnly, false)
}

func (s *Store) qualifyPendingInbox(ctx context.Context, conversationID seam.OpaqueID, boundaryOnly, toolRound bool) ([]seam.InboxItem, bool, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	f := s.flight()
	for {
		changed := quietChanged()
		f.mu.Lock()
		if !f.inboxWritingLocked(conversationID) {
			break
		}
		f.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	// A claim that failed is undone here; one in progress hides its items
	// (pendingOrdered). Neither makes this read fail.
	s.releaseStuckInboxClaimsLocked(ctx, f, conversationID)
	if err := f.checkInboxRehome(conversationID); err != nil {
		f.mu.Unlock()
		return nil, false, err
	}
	items := itemsOf(f.pendingOrdered(conversationID, boundaryOnly))
	f.mu.Unlock()
	if toolRound {
		items = withoutNextTurnNotices(items)
	}
	retained := make([]seam.InboxItem, 0, len(items))
	changed := false
	for _, item := range items {
		if owner := nextTurnMainOwner(item); owner != "" {
			if err := checkAgentMain(owner, item.ConversationID); err != nil {
				var failure seam.TypedError
				if !errors.As(err, &failure) || failure.UnderlyingCause.Type != agentMainChanged {
					return nil, changed, err
				}
				if err := s.FinishInbox(ctx, []seam.OpaqueID{item.ItemID}, "", seam.InboxStateFailed, agentMainChanged); err != nil {
					return nil, changed, err
				}
				continue
			}
		}
		if s.inboxSourcePolicy == nil || item.Origin != "goal" || item.EditedBy != "" {
			retained = append(retained, item)
			continue
		}
		cause, policyErr := s.inboxSourcePolicy(ctx, item)
		if policyErr != nil {
			return nil, changed, policyErr
		}
		if cause == "" {
			retained = append(retained, item)
			continue
		}
		if len(cause) > 128 {
			return nil, changed, fmt.Errorf("conversation: inbox source policy cause exceeds its bound")
		}
		// Cancelled or not, the item is left out of this batch and the batch
		// counts as changed. An item edited, taken or not cancelled meanwhile
		// is decided again at the next gather.
		if !s.cancelPendingInbox(ctx, item, cause) {
			s.log.Info("conversation.inbox.goal_policy_deferred", "module", "conversation", "conversation_id", item.ConversationID,
				"item_id", item.ItemID, "policy_cause", cause, "effect", "left out of this batch; the next gather decides it again")
		}
		changed = true
	}
	return retained, changed, nil
}

func (s *Store) cancelPendingInbox(ctx context.Context, item seam.InboxItem, cause string) bool {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	// Archive and rollover share this conversation's placement lease.
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(item.ConversationID))
	if err != nil {
		s.log.Warn("conversation.wake.supersede_failed", "module", "conversation", "item_id", item.ItemID,
			"conversation_id", item.ConversationID, "cause", err.Error(), "effect", "item remains pending and is not delivered")
		return false
	}
	defer lease.Release()
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.inbox[item.ItemID]
	if !ok || r.mutating || r.rehome != nil || r.claim != nil || r.item.State != "pending" || r.item.Origin != "goal" || r.item.EditedBy != "" || !sameJSON(r.item, item) {
		return false
	}
	if err := inboxMutationIO(f, r, func() error { return s.supersedeGoalWake(ctx, item) }); err != nil {
		s.log.Error("conversation.wake.supersede_failed", "module", "conversation", "item_id", item.ItemID,
			"conversation_id", item.ConversationID, "cause", err.Error(), "effect", "item remains pending and is not delivered")
		return false
	}
	if f.inbox[item.ItemID] != r || !sameJSON(r.item, item) {
		return false
	}
	r.item.State, r.item.Cause, r.item.Revision = "cancelled", cause, r.item.Revision+1
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(r.item.ConversationID), 0)
	s.finishInboxControl(r.item, nil)
	s.log.Info("conversation.inbox.goal_policy_decision", "module", "conversation", "conversation_id", r.item.ConversationID,
		"item_id", item.ItemID, "state", r.item.State, "cause", cause, "revision", r.item.Revision)
	return true
}
