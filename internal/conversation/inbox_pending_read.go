package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CapturePendingInboxInterrupt stamps the exact currently-pending batch with
// its captured operation target. Existing targets are immutable so a replay
// cannot retarget an item to a replacement operation.
func (s *Store) CapturePendingInboxInterrupt(ctx context.Context, coord seam.AttachmentCoordinate, target seam.OpaqueID) (seam.InboxInterruptCapture, error) {
	result := seam.InboxInterruptCapture{PendingItemIDs: []seam.OpaqueID{}, MatchedItemIDs: []seam.OpaqueID{}}
	if s == nil || s.ledger == nil || coord.ConversationID == "" || coord.Endpoint.PrincipalID == "" || target == "" {
		return result, producerUnavailable("inbox_interrupt_scope")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, coord.Endpoint); err != nil {
		return result, err
	}
	if _, err = coordinateTx(ctx, tx, coord.ConversationID); err != nil {
		return result, err
	}
	rows, err := tx.Query(ctx, `SELECT item_id,interrupt_operation_id FROM conversation_inbox
		WHERE conversation_id=? AND principal_id=? AND state='pending' ORDER BY CASE WHEN origin='operator' THEN 0 ELSE 1 END,arrival_sequence`,
		string(coord.ConversationID), string(coord.Endpoint.PrincipalID))
	if err != nil {
		return result, err
	}
	type pendingInterruptRow struct{ itemID, existing string }
	var pending []pendingInterruptRow
	for rows.Next() {
		var itemID, existing string
		if err = rows.Scan(&itemID, &existing); err != nil {
			rows.Close()
			return result, err
		}
		pending = append(pending, pendingInterruptRow{itemID: itemID, existing: existing})
		result.PendingItemIDs = append(result.PendingItemIDs, seam.OpaqueID(itemID))
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	if err = rows.Close(); err != nil {
		return result, err
	}
	for _, row := range pending {
		id := seam.OpaqueID(row.itemID)
		if row.existing == string(target) {
			result.MatchedItemIDs = append(result.MatchedItemIDs, id)
			continue
		}
		if row.existing != "" {
			result.SkippedPriorIntent++
			continue
		}
		updated, updateErr := tx.Exec(ctx, `UPDATE conversation_inbox SET interrupt_operation_id=?
			WHERE item_id=? AND conversation_id=? AND principal_id=? AND state='pending' AND interrupt_operation_id=''`,
			string(target), row.itemID, string(coord.ConversationID), string(coord.Endpoint.PrincipalID))
		if updateErr != nil {
			return result, updateErr
		}
		count, updateErr := updated.RowsAffected()
		if updateErr != nil {
			return result, updateErr
		}
		if count != 1 {
			return result, fmt.Errorf("conversation inbox interrupt target changed during capture")
		}
		result.MatchedItemIDs = append(result.MatchedItemIDs, id)
	}
	if err = tx.Commit(); err != nil {
		return result, err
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
func (s *Store) ListPendingInboxForConversation(ctx context.Context, conversation, principal seam.OpaqueID) ([]seam.InboxItem, error) {
	if s == nil || s.ledger == nil || conversation == "" || principal == "" {
		return nil, producerUnavailable("inbox_read_scope")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, "SELECT "+inboxColumns+" FROM conversation_inbox WHERE conversation_id=? AND principal_id=? AND state='pending' ORDER BY CASE WHEN origin='operator' THEN 0 ELSE 1 END,arrival_sequence", conversation, principal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]seam.InboxItem, 0)
	for rows.Next() {
		item, scanErr := scanInbox(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
