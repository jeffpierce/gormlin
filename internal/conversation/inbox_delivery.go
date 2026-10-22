package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) pendingInboxTx(ctx context.Context, tx *ledger.WriteTx, conversationID seam.OpaqueID, boundary bool) ([]seam.InboxItem, bool, error) {
	query := "SELECT " + inboxColumns + " FROM conversation_inbox WHERE conversation_id=? AND state='pending'"
	if boundary {
		query += " AND origin='operator'"
	}
	query += " ORDER BY CASE WHEN origin='operator' THEN 0 ELSE 1 END,arrival_sequence"
	rows, err := tx.Query(ctx, query, conversationID)
	if err != nil {
		return nil, false, err
	}
	items := []seam.InboxItem{}
	for rows.Next() {
		item, err := scanInbox(rows)
		if err != nil {
			rows.Close()
			return nil, false, err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, false, err
	}
	if err = rows.Close(); err != nil {
		return nil, false, err
	}
	if s.inboxSourcePolicy == nil {
		return items, false, nil
	}
	retained := make([]seam.InboxItem, 0, len(items))
	changed := false
	for _, item := range items {
		if item.Origin != "goal" || item.EditedBy != "" {
			retained = append(retained, item)
			continue
		}
		cause, policyErr := s.inboxSourcePolicy(ctx, tx, item)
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
		cancelled, cancelErr := s.cancelPendingInboxTx(ctx, tx, item, cause)
		if cancelErr != nil {
			return nil, changed, cancelErr
		}
		changed = changed || cancelled
	}
	return retained, changed, nil
}

func (s *Store) cancelPendingInboxTx(ctx context.Context, tx *ledger.WriteTx, item seam.InboxItem, cause string) (bool, error) {
	result, err := tx.Exec(ctx, `UPDATE conversation_inbox SET state='cancelled',cause=?,revision=revision+1
		WHERE item_id=? AND conversation_id=? AND state='pending' AND origin='goal' AND edited_by=''`, cause, string(item.ItemID), string(item.ConversationID))
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed == 0 {
		return false, err
	}
	item.State, item.Cause, item.Revision = "cancelled", cause, item.Revision+1
	if err = finishInboxControlTx(ctx, tx, item); err != nil {
		return false, err
	}
	s.log.Info("conversation.inbox.goal_policy_decision", "module", "conversation", "conversation_id", item.ConversationID,
		"item_id", item.ItemID, "state", item.State, "cause", cause, "revision", item.Revision)
	return true, nil
}

func prepareInboxItemsTx(ctx context.Context, tx *ledger.WriteTx, items []seam.InboxItem, operationID seam.OpaqueID, boundary string, sequence uint64) error {
	for _, item := range items {
		if _, err := tx.Exec(ctx, "UPDATE conversation_inbox SET state='preparing',operation_id=?,boundary=?,sequence=?,revision=revision+1 WHERE item_id=? AND state='pending'",
			operationID, boundary, sequence, item.ItemID); err != nil {
			return err
		}
	}
	return nil
}

// PrepareInboxTurn drains the complete boundary batch and retains its exact
// working turn in the same transaction. No observed inventory or generation
// from a submitter participates in this host-owned delivery.
func (s *Store) PrepareInboxTurn(ctx context.Context, target seam.LiveControlTarget, revision uint64) (batch seam.InboxBatch, err error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return batch, err
	}
	defer tx.Rollback()
	onlyOperator := target.Conversation.StandingAgentID == seam.StandingAgentID
	if onlyOperator {
		child, e := childConversationTx(ctx, tx, target.Conversation.ConversationID, target.PrincipalID)
		if e != nil {
			return batch, e
		}
		if child {
			onlyOperator = false
		}
	}

	items, sourceChanged, err := s.pendingInboxTx(ctx, tx, target.Conversation.ConversationID, onlyOperator)
	if err != nil {
		return batch, err
	}
	if len(items) == 0 {
		if sourceChanged {
			if commitErr := tx.Commit(); commitErr != nil {
				return batch, commitErr
			}
		}
		return batch, nil
	}
	if err = s.qualifyLiveControlTargetTx(ctx, tx, seam.LiveControlActor{PrincipalID: target.PrincipalID}, target); err != nil {
		return batch, err
	}
	var current uint64
	if err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(sequence),0) FROM live_control_working_turns WHERE operation_id=?", target.OperationID).Scan(&current); err != nil {
		return batch, err
	}
	if current != revision {
		return batch, admissionConflict("inbox_working_revision", "The host working transcript changed during inbox delivery.")
	}
	turn := seam.WorkingTurn{Sequence: revision + 1, Role: seam.WorkingTurnUser, SourceUsageAttemptID: target.UsageAttemptID}
	for _, item := range items {
		expanded := seam.InboxContent([]seam.InboxItem{item})
		start := len(turn.Content.Blocks) + len(expanded.Blocks) - len(item.Content.Blocks)
		turn.Content.Blocks = append(turn.Content.Blocks, expanded.Blocks...)

		turn.ControlLinks = append(turn.ControlLinks, seam.WorkingTurnControlLink{InboxItemID: item.ItemID, InboxEditedBy: item.EditedBy, InboxProvenance: item.Provenance, Boundary: "tool_round", InboxOrigin: item.Origin, InboxSourceRef: item.SourceRef, InboxBlockStart: start, InboxBlockCount: len(item.Content.Blocks)})
	}
	content, links, digest, err := workingTurnPayload(turn)
	if err != nil {
		return batch, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO live_control_working_turns(operation_id,sequence,role,content_json,source_usage_attempt_id,control_links_json,digest,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		target.OperationID, turn.Sequence, turn.Role, string(content), target.UsageAttemptID, string(links), digest, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return batch, err
	}
	if err = prepareInboxItemsTx(ctx, tx, items, target.OperationID, "tool_round", turn.Sequence); err != nil {
		return batch, err
	}
	if err = tx.Commit(); err != nil {
		return batch, err
	}
	for i := range items {
		items[i].State, items[i].OperationID, items[i].Boundary, items[i].Sequence = "preparing", target.OperationID, "tool_round", turn.Sequence
	}
	s.log.Info("conversation.inbox.prepared", "module", "conversation", "conversation_id", target.Conversation.ConversationID, "operation_id", target.OperationID, "boundary", "tool_round", "item_count", len(items), "sequence", turn.Sequence, "model_delivery", false)
	return seam.InboxBatch{Items: items, Turn: &turn, Revision: turn.Sequence}, nil
}

func (s *Store) PrepareInboxStart(ctx context.Context, conversationID seam.OpaqueID) ([]seam.InboxItem, error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	items, sourceChanged, err := s.pendingInboxTx(ctx, tx, conversationID, false)
	if err != nil {
		return items, err
	}
	if len(items) == 0 {
		if sourceChanged {
			if err = tx.Commit(); err != nil {
				return nil, err
			}
		}
		return items, nil
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) FinishInbox(ctx context.Context, ids []seam.OpaqueID, operationID seam.OpaqueID, state, cause string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if state == "pending" || (state == "failed" && cause != "provider_handoff_uncertain") {
			// No request was handed off. Remove only this unconsumed correction
			// row; completed provider/tool work before it remains immutable.
			if _, err = tx.Exec(ctx, `DELETE FROM live_control_working_turns WHERE operation_id=? AND sequence IN
				(SELECT sequence FROM conversation_inbox WHERE item_id=? AND state='preparing' AND boundary='tool_round')`, operationID, id); err != nil {
				return err
			}
		}
		result, writeErr := tx.Exec(ctx, `UPDATE conversation_inbox SET state=?,operation_id=?,cause=?,revision=revision+1 WHERE item_id=?
			AND ((state='preparing' AND operation_id=?) OR (state='pending' AND ?=''))`, state, operationID, cause, id, operationID, operationID)
		if writeErr != nil {
			return writeErr
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if changed == 0 {
			continue
		}
		if state == "pending" {
			if _, err = tx.Exec(ctx, "UPDATE conversation_inbox SET operation_id='',boundary='',sequence=0,delivery_attempt_id='' WHERE item_id=?", id); err != nil {
				return err
			}
		}
		if err != nil {
			return err
		}
		// The durable frame shares the owning operation and is replayed by the
		// normal journal. Item identity, not text, identifies the inline input.
		item, loadErr := scanInbox(tx.QueryRow(ctx, "SELECT "+inboxColumns+" FROM conversation_inbox WHERE item_id=?", id))
		if loadErr != nil {
			return loadErr
		}
		if err := finishInboxControlTx(ctx, tx, item); err != nil {
			return err
		}
		if operationID != "" {
			raw, marshalErr := json.Marshal(map[string]any{"item": item})
			if marshalErr != nil {
				return marshalErr
			}
			_, err = appendCanonicalFrameTx(ctx, tx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{FrameID: seam.NewOpaqueID(), ConversationID: item.ConversationID},
				OperationID: operationID, SchemaVersion: "gormlin.conversation.inbox.changed.v1", EventKey: "inbox:" + string(id) + ":" + state,
				Payload: raw, CreatedAt: time.Now().UTC()}, nil)
			if err != nil {
				return err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for _, id := range ids {
		s.log.Info("conversation.inbox.delivery", "module", "conversation", "item_id", id, "operation_id", operationID, "state", state, "cause", cause)
	}
	return nil
}
