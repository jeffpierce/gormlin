package teams

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecoverPending reconciles pending/accepted/interrupted/held rows against the real
// conversation invocation. It never retries a provider effect.
func (a *Authority) RecoverPending(ctx context.Context, limit int) (int, error) {
	if a == nil || a.store == nil {
		return 0, fmt.Errorf("teams: authority unavailable")
	}
	return a.store.ReconcilePending(ctx, limit)
}

// ReconcilePending reads actual conversation work and only then updates the
// Teams projection. It never calls a provider or retries an interrupted effect.
func (s *Store) ReconcilePending(ctx context.Context, limit int) (int, error) {
	if s == nil || s.homes == nil || s.conversations == nil {
		return 0, fmt.Errorf("teams: cannot check pending deliveries: the Teams store or conversation reader is unavailable")
	}
	pending, err := s.Pending(ctx, limit)
	if err != nil {
		return 0, err
	}
	changed, failed := 0, 0
	for _, item := range pending {
		reconcile := s.reconcileOne
		if item.Delivery.WorkOriginID == "" {
			// A delivery whose wake belongs to an earlier run has no live work
			// to read; its conversation transcript is the record of what ran.
			reconcile = s.reconcileDurable
		}
		settled, err := reconcile(ctx, item)
		if err != nil {
			// One delivery that cannot be read must not hide the others; its
			// cause is in the log and in the diagnostics line.
			failed++
			continue
		}
		if settled {
			changed++
		}
	}
	if failed == 0 {
		s.mu.Lock()
		s.lastError = ""
		s.mu.Unlock()
	}
	return changed, nil
}

// reconcileOne reads one delivery's inbox wake. A completed reply in a team
// channel is posted as the agent's post before the delivery is settled, so a
// failed post is tried again on the next pass.
func (s *Store) reconcileOne(ctx context.Context, item PendingDelivery) (bool, error) {
	id := item.Delivery.DeliveryID
	producer, identity, err := s.OpenProducer(ctx, ctx, seam.OpaqueID(id))
	if err != nil {
		s.noteError("open producer", id, err)
		return false, err
	}
	snapshot, err := s.conversations.ReadInboxWake(ctx, producer, seam.OpaqueID(item.Delivery.WorkOriginID))
	if err != nil {
		s.noteError("read inbox wake", id, err)
		return false, err
	}
	receipt, ok, err := deliveryReceiptFromInbox(item.Message, item.Delivery, identity, snapshot)
	if err != nil {
		s.noteError("qualify inbox wake", id, err)
		return false, err
	}
	if !ok {
		return false, nil
	}
	if receipt.State == DeliveryCompleted && snapshot.Result != nil {
		if err = s.postReply(item, snapshot.Result.Response); err != nil {
			s.noteError("post reply", id, err)
			return false, err
		}
	}
	if err = s.Settle(ctx, id, receipt); err != nil {
		s.noteError("settle", id, err)
		return false, err
	}
	return true, nil
}

func deliveryReceiptFromInbox(message Message, delivery Delivery, identity seam.WorkProducerIdentity, view seam.InboxDelivery) (DeliveryReceipt, bool, error) {
	item := view.Item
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
			receipt.State = DeliveryHeld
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
	return receiptFromResult(receipt, view.Result), true, nil
}

// receiptFromResult maps a committed result onto the delivery outcome. The
// live inbox read and the transcript read of an earlier run agree through it.
func receiptFromResult(receipt DeliveryReceipt, result *seam.Result) DeliveryReceipt {
	receipt.ReceiptID = string(result.ReceiptID)
	switch result.Outcome {
	case seam.OutcomeCompleted:
		receipt.State = DeliveryCompleted
	case seam.OutcomeFailed, seam.OutcomeCancelled:
		receipt.State = DeliveryFailed
	case seam.OutcomeHeld:
		receipt.State = DeliveryHeld
	case seam.OutcomeInterrupted:
		receipt.State = DeliveryInterrupted
	default:
		raw := string(result.Outcome)
		if len(raw) > 64 {
			raw = raw[:64]
		}
		receipt.State, receipt.Error = DeliveryFailed, "unrecognized_outcome:"+raw
	}
	if result.Error != nil && result.Error.Code != "" {
		receipt.Error = string(result.Error.Code)
	}
	return receipt
}
