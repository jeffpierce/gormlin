package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The inbox claim and dispatch reservation commit together. A crash cannot
// leave an unowned preparing batch or replay a pending paid operation.
var errInboxLifecycleChanged = errors.New("conversation: pending goal input was cancelled by lifecycle policy")

func (s *Store) claimInboxStart(ctx context.Context, cmd seam.SendCommand, operationID seam.OpaqueID) error {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	if len(cmd.InboxItems) == 0 {
		return nil
	}
	all, sourceChanged, err := s.pendingInbox(ctx, cmd.ConversationID, false)
	if err != nil {
		return err
	}
	if sourceChanged {
		return errInboxLifecycleChanged
	}
	if err = validatePendingInboxSnapshot(all, cmd.InboxItems, cmd.InboxBatch); err != nil {
		return err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rolloverFences[cmd.ConversationID] != "" {
		return inboxClaimRecoveryPending()
	}
	hold := f.inboxStartHolds[cmd.ConversationID]
	owner := ownInboxStartLocked(ctx, f, cmd.ConversationID)
	if hold != nil && (owner != hold || hold.command != cmd.CommandID || hold.operation != operationID || cmd.Origin == nil || cmd.Origin.Endpoint.PrincipalID != hold.principal) {
		return inboxStartPending()
	}
	if err = f.checkInboxRehome(cmd.ConversationID); err != nil {
		return err
	}
	if err = validatePendingInboxSnapshot(inboxStartRows(f, f.pendingOrdered(cmd.ConversationID, false), owner), cmd.InboxItems, cmd.InboxBatch); err != nil {
		return err
	}
	items := make([]seam.InboxItem, 0, len(cmd.InboxItems))
	for _, id := range cmd.InboxItems {
		r := f.inbox[id]
		if r == nil || r.item.ConversationID != cmd.ConversationID {
			return conversationMissing("inbox_item_missing")
		}
		if r.item.State != "pending" {
			return journalError(seam.CodeConversationBusy, "inbox_already_claimed", "The saved message is already being delivered.")
		}
		items = append(items, r.item)
	}
	if err = validatePendingInboxSnapshot(items, cmd.InboxItems, cmd.InboxBatch); err != nil {
		return err
	}
	if !reflect.DeepEqual(seam.InboxContent(items), cmd.Input) {
		return journalError(seam.CodeGenerationStale, "inbox_input_changed", "The pending message changed before delivery; the host will use its latest content.")
	}
	claim, err := s.beginInboxClaimLocked(ctx, f, items, operationID, "next_turn", 0)
	if err != nil {
		return err
	}
	f.prepareInboxItemsLocked(ctx, items, operationID, "next_turn", 0)
	if claim != nil {
		claim.preparing = true
	}
	s.log.Info("conversation.inbox.claimed", "module", "conversation", "conversation_id", cmd.ConversationID, "operation_id", operationID, "item_count", len(items), "boundary", "next_turn")
	return nil
}

// validatePendingInboxSnapshot is shared by continuation planning/admission
// and ordinary inbox dispatch so arrival/edit races produce one refresh signal.
func validatePendingInboxSnapshot(current []seam.InboxItem, ids []seam.OpaqueID, claimed []seam.InboxItem) error {
	if len(current) != len(ids) {
		return journalError(seam.CodeGenerationStale, "inbox_batch_changed", "Pending inputs changed; the host will gather the complete batch.")
	}
	for i := range ids {
		if current[i].ItemID != ids[i] {
			return journalError(seam.CodeGenerationStale, "inbox_batch_changed", "Pending input order changed; the host will gather the complete batch.")
		}
	}
	if len(claimed) > 0 {
		actual, err := json.Marshal(current)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(claimed)
		if err != nil {
			return err
		}
		if string(actual) != string(encoded) {
			return journalError(seam.CodeGenerationStale, "inbox_batch_changed", "Pending source metadata changed; the host will gather the complete batch.")
		}
	}
	return nil
}
