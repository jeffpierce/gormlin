package teams

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// DeliveryReply is projected only from this delivery's committed result
// frame. It is not copied into the Teams ledger and never follows a latest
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
		producer, identity, err := s.OpenProducer(ctx, ctx, seam.OpaqueID(deliveries[i].DeliveryID))
		if err != nil {
			return err
		}
		snapshot, err := s.conversations.ReadInboxWake(ctx, producer, seam.OpaqueID(deliveries[i].WorkOriginID))
		if err != nil {
			return err
		}
		result, err := qualifiedDeliveryResult(deliveries[i], identity, snapshot)
		if err != nil {
			return err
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
	if snapshot.Item.ItemID != seam.OpaqueID(delivery.WorkOriginID) || snapshot.Item.ConversationID != seam.OpaqueID(delivery.ConversationID) || snapshot.Item.Origin != "agent" || snapshot.Item.SourceRef != teamsInboxSourceRef(string(identity.PrincipalID), delivery.DeliveryID) {
		return nil, fmt.Errorf("teams: committed inbox item identity disagrees")
	}
	if snapshot.Accepted == nil || snapshot.Result == nil {
		return nil, nil
	}
	accepted, result := snapshot.Accepted, snapshot.Result
	if string(accepted.OperationID) != delivery.OperationID || accepted.State != seam.AcceptanceAccepted || string(accepted.StandingAgentID) != delivery.TargetAgentID || string(accepted.ConversationID) != delivery.ConversationID || accepted.ReceiptID != seam.OpaqueID(delivery.ReceiptID) || string(result.OperationID) != delivery.OperationID || string(result.ReceiptID) != delivery.ReceiptID || string(result.StandingAgentID) != delivery.TargetAgentID || string(result.ConversationID) != delivery.ConversationID {
		return nil, fmt.Errorf("teams: committed delivery result identity disagrees")
	}
	return result, nil
}
