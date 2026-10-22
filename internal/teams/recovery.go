package teams

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Pending returns deliveries whose durable work may have a newer retained
// invocation/result observation. It includes uncertain rows for readback, but
// reconciliation never turns that into an automatic provider retry.
func (s *Store) Pending(ctx context.Context, limit int) ([]PendingDelivery, error) {
	if s == nil || s.ledger == nil {
		return nil, fmt.Errorf("teams: store unavailable")
	}
	if limit < 1 || limit > 100 {
		limit = 100
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT message_id,delivery_id FROM teams_deliveries WHERE state IN ('pending','accepted','uncertain') ORDER BY created_at,delivery_id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	var ids [][2]string
	for rows.Next() {
		var id [2]string
		if err := rows.Scan(&id[0], &id[1]); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := make([]PendingDelivery, 0, len(ids))
	for _, id := range ids {
		message, deliveries, err := s.LoadByID(ctx, id[0])
		if err != nil {
			return nil, err
		}
		for _, delivery := range deliveries {
			if delivery.DeliveryID == id[1] && (delivery.State == DeliveryPending || delivery.State == DeliveryAccepted || delivery.State == DeliveryUncertain) {
				out = append(out, PendingDelivery{Message: message, Delivery: delivery})
				break
			}
		}
	}
	return out, nil
}

// RecoverPending reconciles pending/accepted/uncertain rows against the real
// conversation invocation. It never retries a provider effect.
func (a *Authority) RecoverPending(ctx context.Context, limit int) (int, error) {
	if a == nil || a.store == nil {
		return 0, fmt.Errorf("teams: authority unavailable")
	}
	return a.store.ReconcilePending(ctx, limit)
}

// ReconcilePending reads actual conversation work and only then updates the
// Teams projection. It never calls a provider or retries an uncertain effect.
func (s *Store) ReconcilePending(ctx context.Context, limit int) (int, error) {
	if s == nil || s.ledger == nil || s.conversations == nil {
		return 0, fmt.Errorf("teams: reconciliation authority unavailable")
	}
	pending, err := s.Pending(ctx, limit)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, item := range pending {
		if item.Delivery.WorkOriginID == "" {
			// Pre-58 rows remain visible as pending; there is no honest work
			// authority to reconcile them after the migration boundary.
			continue
		}
		producer, identity, openErr := s.OpenProducer(ctx, ctx, seam.OpaqueID(item.Delivery.DeliveryID))
		if openErr != nil {
			return changed, openErr
		}
		snapshot, readErr := s.conversations.ReadInboxWake(ctx, producer, seam.OpaqueID(item.Delivery.WorkOriginID))
		if readErr != nil {
			return changed, readErr
		}
		receipt, ok, qualifyErr := deliveryReceiptFromInbox(item.Message, item.Delivery, identity, snapshot)
		if qualifyErr != nil {
			return changed, qualifyErr
		}
		if !ok {
			continue
		}
		if err := s.Settle(ctx, item.Delivery.DeliveryID, receipt); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

func deliveryReceiptFromInbox(message Message, delivery Delivery, identity seam.WorkProducerIdentity, view seam.InboxDelivery) (DeliveryReceipt, bool, error) {
	item := view.Item
	if string(item.ItemID) != delivery.WorkOriginID || string(item.ConversationID) != delivery.ConversationID || item.Origin != "agent" || item.SourceRef != teamsInboxSourceRef(string(identity.PrincipalID), delivery.DeliveryID) ||
		(item.EditedBy != "" && item.EditedBy != identity.PrincipalID) || (item.EditedBy == "" && !reflect.DeepEqual(item.Content, seam.TextContent(message.Body))) {
		return DeliveryReceipt{}, false, fmt.Errorf("teams: inbox item identity disagrees with delivery provenance")
	}
	if view.Accepted == nil {
		// Source admission is immutable. Removing or failing its pending inbox
		// delivery settles this projection without inventing provider evidence.
		if item.OperationID == "" && item.State == "removed" {
			return DeliveryReceipt{State: DeliveryFailed, Error: "inbox_removed", ObservedAt: time.Now().UTC()}, true, nil
		}
		if item.OperationID == "" && item.State == "failed" {
			cause := item.Cause
			if cause == "" {
				cause = "inbox_delivery_failed"
			}
			return DeliveryReceipt{State: DeliveryFailed, Error: cause, ObservedAt: time.Now().UTC()}, true, nil
		}
		return DeliveryReceipt{}, false, nil
	}
	accepted := view.Accepted
	if accepted.OperationID == "" || string(accepted.StandingAgentID) != delivery.TargetAgentID || string(accepted.ConversationID) != delivery.ConversationID {
		return DeliveryReceipt{}, false, fmt.Errorf("teams: shared inbox acceptance identity disagrees")
	}
	receipt := DeliveryReceipt{OperationID: string(accepted.OperationID), State: DeliveryAccepted, ObservedAt: time.Now().UTC()}
	if accepted.State == seam.AcceptanceRejected || accepted.State == seam.AcceptanceHeld {
		receipt.State = DeliveryFailed
		if accepted.State == seam.AcceptanceHeld {
			receipt.State = DeliveryUncertain
		}
		if accepted.Error != nil && accepted.Error.Code != "" {
			receipt.Error = string(accepted.Error.Code)
		} else if accepted.Hold != nil {
			receipt.Error = string(accepted.Hold.HoldID)
		}
		return receipt, true, nil
	}
	if accepted.State != seam.AcceptanceAccepted {
		return DeliveryReceipt{}, false, fmt.Errorf("teams: inbox acceptance state is invalid")
	}
	if view.Result == nil {
		return receipt, true, nil
	}
	result := view.Result
	if result.OperationID != accepted.OperationID || result.ReceiptID == "" || result.ReceiptID != accepted.ReceiptID || string(result.StandingAgentID) != delivery.TargetAgentID || string(result.ConversationID) != delivery.ConversationID {
		return DeliveryReceipt{}, false, fmt.Errorf("teams: shared inbox result identity disagrees")
	}
	receipt.ReceiptID = string(result.ReceiptID)
	switch result.Outcome {
	case seam.OutcomeCompleted:
		receipt.State = DeliveryCompleted
	case seam.OutcomeFailed, seam.OutcomeCancelled:
		receipt.State = DeliveryFailed
	case seam.OutcomeHeld, seam.OutcomeUncertain:
		receipt.State = DeliveryUncertain
	default:
		receipt.State = DeliveryUncertain
	}
	if result.Error != nil && result.Error.Code != "" {
		receipt.Error = string(result.Error.Code)
	}
	return receipt, true, nil
}
