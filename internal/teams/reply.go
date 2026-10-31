package teams

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// DeliveryReply is projected only from this delivery's committed result
// frame. It is not copied into the Teams state and never follows a latest
// conversation head.
type DeliveryReply struct {
	OperationID    string
	ReceiptID      string
	ConversationID string
	HeadID         string
	Generation     int
	ObservedAt     time.Time
	Response       *seam.Content
}

func (s *Store) attachDeliveryReplies(ctx context.Context, deliveries []Delivery) error {
	for i := range deliveries {
		if (deliveries[i].State != DeliveryCompleted && deliveries[i].State != DeliveryFailed) || deliveries[i].WorkOriginID == "" || deliveries[i].OperationID == "" || deliveries[i].ReceiptID == "" {
			continue
		}
		// A reply that cannot be read leaves that delivery without one; the
		// message and the other deliveries still show.
		producer, identity, err := s.OpenProducer(ctx, ctx, seam.OpaqueID(deliveries[i].DeliveryID))
		if err != nil {
			s.noteError("open producer for reply", deliveries[i].DeliveryID, err)
			continue
		}
		snapshot, err := s.conversations.ReadInboxWake(ctx, producer, seam.OpaqueID(deliveries[i].WorkOriginID))
		if err != nil {
			s.noteError("read reply", deliveries[i].DeliveryID, err)
			continue
		}
		result, err := qualifiedDeliveryResult(deliveries[i], identity, snapshot)
		if err != nil {
			s.noteError("qualify reply", deliveries[i].DeliveryID, err)
			continue
		}
		if result == nil {
			continue
		}
		deliveries[i].ExecutionOutcome = result.Outcome
		if result.Outcome == seam.OutcomeCompleted && result.Response != nil {
			deliveries[i].Reply = &DeliveryReply{OperationID: deliveries[i].OperationID, ReceiptID: deliveries[i].ReceiptID, ConversationID: deliveries[i].ConversationID, HeadID: string(result.ConversationHeadID), Generation: result.ConversationGeneration, ObservedAt: result.CreatedAt, Response: result.Response}
		}
	}
	return nil
}

func qualifiedDeliveryResult(delivery Delivery, identity seam.WorkProducerIdentity, snapshot seam.InboxDelivery) (*seam.Result, error) {
	if snapshot.Accepted == nil || snapshot.Result == nil {
		return nil, nil
	}
	result := snapshot.Result
	return result, nil
}
