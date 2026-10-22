package teams

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// Settle is idempotent for the same durable evidence. Reconciliation can
// observe one committed invocation more than once without changing its
// timestamp or emitting another activity row.
func (s *Store) Settle(ctx context.Context, deliveryID string, receipt DeliveryReceipt) error {
	if receipt.State != DeliveryAccepted && receipt.State != DeliveryCompleted && receipt.State != DeliveryFailed && receipt.State != DeliveryUncertain {
		return fmt.Errorf("teams: invalid delivery receipt state %q", receipt.State)
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var currentState, currentOperation, currentReceipt, currentError, messageID, targetAgent string
	if err := tx.QueryRow(ctx, `SELECT message_id,target_agent_id,state,COALESCE(operation_id,''),COALESCE(receipt_id,''),COALESCE(error,'') FROM teams_deliveries WHERE delivery_id=?`, deliveryID).Scan(&messageID, &targetAgent, &currentState, &currentOperation, &currentReceipt, &currentError); err != nil {
		return err
	}
	if currentState == string(receipt.State) && currentOperation == receipt.OperationID && currentReceipt == receipt.ReceiptID && currentError == receipt.Error {
		return tx.Commit()
	}
	if currentState == string(DeliveryCompleted) || currentState == string(DeliveryFailed) {
		return fmt.Errorf("teams: delivery %q is already settled", deliveryID)
	}
	settled := receipt.ObservedAt
	if settled.IsZero() {
		settled = time.Now().UTC()
	}
	if _, err = tx.Exec(ctx, `UPDATE teams_deliveries SET operation_id=?,receipt_id=?,state=?,error=?,settled_at=? WHERE delivery_id=? AND state IN ('pending','accepted','uncertain')`, nullable(receipt.OperationID), nullable(receipt.ReceiptID), receipt.State, nullable(receipt.Error), settled.Format(time.RFC3339Nano), deliveryID); err != nil {
		return err
	}
	if err := refreshMessageState(ctx, tx, messageID); err != nil {
		return err
	}
	if receipt.State == DeliveryCompleted || receipt.State == DeliveryFailed || receipt.State == DeliveryUncertain {
		var message Message
		var channel, state, created string
		if err := tx.QueryRow(ctx, `SELECT sequence,message_id,command_id,sender_id,channel_kind,COALESCE(target_agent_id,''),COALESCE(channel_id,''),channel_revision,body,state,created_at FROM teams_messages WHERE message_id=?`, messageID).Scan(&message.Sequence, &message.MessageID, &message.CommandID, &message.SenderID, &channel, &message.TargetAgentID, &message.ChannelID, &message.ChannelRevision, &message.Body, &state, &created); err != nil {
			return err
		}
		message.Channel, message.State = ChannelKind(channel), DeliveryState(state)
		message.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		event := Delivery{DeliveryID: deliveryID, MessageID: messageID, TargetAgentID: targetAgent, OperationID: receipt.OperationID, ReceiptID: receipt.ReceiptID, State: receipt.State, Error: receipt.Error}
		if err := insertActivityTx(ctx, tx, message, &event, activityKind(receipt.State), settled); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func refreshMessageState(ctx context.Context, tx *ledger.WriteTx, messageID string) error {
	var pending, uncertain, failed, total int
	if err := tx.QueryRow(ctx, `SELECT count(*),sum(CASE WHEN state='pending' OR state='accepted' THEN 1 ELSE 0 END),sum(CASE WHEN state='uncertain' THEN 1 ELSE 0 END),sum(CASE WHEN state='failed' THEN 1 ELSE 0 END) FROM teams_deliveries WHERE message_id=?`, messageID).Scan(&total, &pending, &uncertain, &failed); err != nil {
		return err
	}
	state := DeliveryCompleted
	if pending > 0 {
		state = DeliveryPending
	} else if uncertain > 0 {
		state = DeliveryUncertain
	} else if failed == total {
		state = DeliveryFailed
	} else if failed > 0 {
		state = DeliveryUncertain
	}
	_, err := tx.Exec(ctx, `UPDATE teams_messages SET state=? WHERE message_id=?`, state, messageID)
	return err
}
