package teams

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// transcriptWake reads what the delivery's conversation transcript recorded for
// its wake. The inbox item carried teamsInboxSourceRef, so the transcript, not
// this process's memory, says which operation ran and what it answered.
func (s *Store) transcriptWake(ctx context.Context, message Message, delivery Delivery) (*conversation.TranscriptWake, error) {
	if s.conversations == nil {
		return nil, nil
	}
	notBefore := teamsTranscriptWakeNotBefore(delivery.CreatedAt)
	return s.conversations.ReadTranscriptWakeSince(ctx, seam.OpaqueID(delivery.ConversationID), teamsInboxSourceRef(message.SenderID, delivery.DeliveryID), notBefore)
}

// attachTranscriptReply fills a delivery settled by an earlier run: work
// origin, operation, receipt, outcome and the reply, all from the transcript.
// A delivery the transcript does not know stays as it is.
func (s *Store) attachTranscriptReply(ctx context.Context, message Message, delivery *Delivery) {
	wake, err := s.transcriptWake(ctx, message, *delivery)
	if err != nil {
		s.noteError("read transcript wake", delivery.DeliveryID, err)
		return
	}
	if wake == nil {
		return
	}
	delivery.WorkOriginID = string(wake.WorkOriginID)
	if delivery.OperationID == "" {
		delivery.OperationID = string(wake.OperationID)
	}
	if wake.Result == nil {
		return
	}
	if delivery.ReceiptID == "" {
		delivery.ReceiptID = string(wake.Result.ReceiptID)
	}
	setDeliveryReply(delivery, wake.Result)
}

// reconcileDurable settles a delivery left unsettled by an earlier run from its
// conversation transcript. Nothing is retried: when the transcript holds no
// result, the delivery keeps the interrupted state it was loaded with.
func (s *Store) reconcileDurable(ctx context.Context, item PendingDelivery) (bool, error) {
	id := item.Delivery.DeliveryID
	wake, err := s.transcriptWake(ctx, item.Message, item.Delivery)
	if err != nil {
		s.noteError("read transcript wake", id, err)
		return false, err
	}
	if wake == nil || wake.Result == nil {
		return false, nil
	}
	receipt := receiptFromResult(DeliveryReceipt{OperationID: string(wake.OperationID), ObservedAt: wake.Result.CreatedAt}, wake.Result)
	if receipt.State == item.Delivery.State {
		return false, nil
	}
	if receipt.State == DeliveryCompleted {
		if err = s.postReply(item, wake.Result.Response); err != nil {
			s.noteError("post reply", id, err)
			return false, err
		}
	}
	if err = s.Settle(ctx, id, receipt); err != nil {
		s.noteError("settle", id, err)
		return false, err
	}
	s.log.Info("teams.delivery_recovered_from_transcript", "module", "teams", "delivery_id", id, "conversation_id", item.Delivery.ConversationID,
		"operation_id", receipt.OperationID, "was", item.Delivery.State, "state", receipt.State)
	return true, nil
}
