package teams

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// Settle records a delivery outcome. The same evidence twice changes nothing.
// A terminal outcome is appended to the destination transcript as a delivery
// line; "accepted" is in-process only.
func (s *Store) Settle(ctx context.Context, deliveryID string, receipt DeliveryReceipt) error {
	if receipt.State != DeliveryAccepted && receipt.State != DeliveryCompleted && receipt.State != DeliveryFailed && receipt.State != DeliveryInterrupted && receipt.State != DeliveryHeld {
		return fmt.Errorf("teams: invalid delivery receipt state %q", receipt.State)
	}
	s.mu.Lock()
	defer s.release()
	if err := s.loadLocked(); err != nil {
		return err
	}
	rec, ok := s.dels[deliveryID]
	if !ok {
		return fmt.Errorf("teams: delivery %q not found", deliveryID)
	}
	var item *Delivery
	for _, candidate := range rec.ds {
		if candidate.DeliveryID == deliveryID {
			item = candidate
		}
	}
	if item.State == receipt.State && item.OperationID == receipt.OperationID && item.ReceiptID == receipt.ReceiptID && item.Error == receipt.Error {
		return nil
	}
	if item.State == DeliveryCompleted || item.State == DeliveryFailed {
		return fmt.Errorf("teams: delivery %q is already settled", deliveryID)
	}
	settled := receipt.ObservedAt
	if settled.IsZero() {
		settled = time.Now().UTC()
	}
	if terminal(receipt.State) {
		line := transcriptLine{Kind: lineDelivery, MessageID: rec.m.MessageID, DeliveryID: deliveryID, TargetAgentID: item.TargetAgentID,
			ConversationID: item.ConversationID, State: string(receipt.State), Error: receipt.Error, At: settled}
		if err := s.appendLocked(rec.dest, line); err != nil {
			return err
		}
	} else {
		item.State = receipt.State
	}
	item.OperationID, item.ReceiptID, item.Error, item.SettledAt = receipt.OperationID, receipt.ReceiptID, receipt.Error, &settled
	if !terminal(receipt.State) {
		item.SettledAt = nil
	}
	refreshMessageState(rec)
	s.dirty = true
	s.log.Info("teams.delivery_settled", "message_id", rec.m.MessageID, "delivery_id", deliveryID, "state", receipt.State, "operation_id", receipt.OperationID, "cause", receipt.Error)
	return nil
}

// Pending returns deliveries whose in-process work may have a newer inbox
// observation. It includes interrupted ones for readback, but reconciliation
// never turns that into an automatic provider retry.
func (s *Store) Pending(ctx context.Context, limit int) ([]PendingDelivery, error) {
	if s == nil || s.homes == nil {
		return nil, fmt.Errorf("teams: store unavailable")
	}
	if limit < 1 || limit > 100 {
		limit = 100
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	var out []PendingDelivery
	for _, rec := range s.msgs {
		for _, item := range rec.ds {
			if item.State == DeliveryPending || item.State == DeliveryAccepted || item.State == DeliveryInterrupted || item.State == DeliveryHeld {
				copied := *item
				copied.Target = s.targets[item.DeliveryID]
				out = append(out, PendingDelivery{Message: *rec.m, Delivery: copied})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Delivery, out[j].Delivery
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.DeliveryID < b.DeliveryID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
