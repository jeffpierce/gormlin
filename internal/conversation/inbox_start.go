package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The inbox claim and dispatch reservation commit together. A crash cannot
// leave an unowned preparing batch or replay a pending paid operation.
var errInboxLifecycleChanged = errors.New("conversation: pending goal input was cancelled by lifecycle policy")

func (s *Store) claimInboxStartTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.SendCommand, operationID seam.OpaqueID) error {
	if len(cmd.InboxItems) == 0 {
		return nil
	}
	all, sourceChanged, err := s.pendingInboxTx(ctx, tx, cmd.ConversationID, false)
	if err != nil {
		return err
	}
	if sourceChanged {
		return errInboxLifecycleChanged
	}
	if err = validatePendingInboxSnapshot(all, cmd.InboxItems, cmd.InboxBatch); err != nil {
		return err
	}
	items := make([]seam.InboxItem, 0, len(cmd.InboxItems))
	for _, id := range cmd.InboxItems {
		item, err := scanInbox(tx.QueryRow(ctx, "SELECT "+inboxColumns+" FROM conversation_inbox WHERE item_id=? AND conversation_id=?", id, cmd.ConversationID))
		if err != nil {
			return err
		}
		if item.State != "pending" {
			return journalError(seam.CodeConversationBusy, "inbox_already_claimed", "The saved message is already being delivered.")
		}
		items = append(items, item)
	}
	if err = validatePendingInboxSnapshot(items, cmd.InboxItems, cmd.InboxBatch); err != nil {
		return err
	}
	if !reflect.DeepEqual(seam.InboxContent(items), cmd.Input) {
		return journalError(seam.CodeGenerationStale, "inbox_input_changed", "The pending message changed before delivery; the host will use its latest content.")
	}
	return prepareInboxItemsTx(ctx, tx, items, operationID, "next_turn", 0)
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
