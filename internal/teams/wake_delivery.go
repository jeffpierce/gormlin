package teams

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	teamsDeliveryProducerKind = "teams.delivery"
	teamsDeliveryRevision     = 1
)

func deliveryCoordinate(target DeliveryTarget) seam.ConversationCoordinate {
	return seam.ConversationCoordinate{ConversationID: seam.OpaqueID(target.ConversationID), StandingAgentID: seam.OpaqueID(target.StandingAgentID), HeadID: seam.OpaqueID(target.HeadID), Generation: target.Generation}
}

func teamsInboxSourceRef(senderID, deliveryID string) string {
	return "Teams sender " + senderID + " delivery " + deliveryID
}

// queueWake puts one delivery into the target conversation's inbox and records
// the work origin on the in-process delivery. It runs outside the store lock:
// the producer's validator reads the store.
func (s *Store) queueWake(ctx context.Context, message Message, delivery Delivery) error {
	if s.conversations == nil {
		return fmt.Errorf("teams: conversation work authority unavailable")
	}
	if delivery.Target == nil || !delivery.Target.Valid() {
		return ErrTargetUnavailable
	}
	binding, legacy := delivery.Target.AdmissionBinding()
	route, current := delivery.Target.AdmissionRouteModel()
	if legacy == current {
		return fmt.Errorf("teams: delivery provider selection is unavailable or ambiguous")
	}
	target := deliveryCoordinate(*delivery.Target)
	identity := seam.WorkProducerIdentity{Kind: teamsDeliveryProducerKind, ResourceID: seam.OpaqueID(delivery.DeliveryID), PrincipalID: seam.OpaqueID(message.SenderID), StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
	producer, err := s.conversations.NewWorkProducer(ctx, identity, s.deliveryValidator(identity))
	if err != nil {
		return err
	}
	command := seam.WakeCreateCommand{CommandID: seam.OpaqueID(delivery.DeliveryID), ProducerRevision: teamsDeliveryRevision, Source: target, Destination: target, Binding: binding, RouteModel: route, ExpectedConfigRevision: delivery.Target.ExpectedConfigRevision, Input: seam.TextContent(message.Body), InboxOrigin: "agent", InboxSourceRef: teamsInboxSourceRef(message.SenderID, delivery.DeliveryID)}
	wake, err := s.conversations.AdmitInboxWakeTx(ctx, nil, producer, command)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.dels[delivery.DeliveryID]
	if !ok {
		return fmt.Errorf("teams: delivery %q disappeared while its wake was queued", delivery.DeliveryID)
	}
	for _, item := range rec.ds {
		if item.DeliveryID == delivery.DeliveryID {
			item.WorkOriginID, item.ProducerRevision = string(wake.WorkOriginID), wake.ProducerRevision
		}
	}
	s.log.Info("teams.wake_queued", "message_id", message.MessageID, "delivery_id", delivery.DeliveryID, "work_origin_id", wake.WorkOriginID, "conversation_id", delivery.ConversationID)
	return nil
}

func (s *Store) OpenProducer(ctx, lifetime context.Context, resourceID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	if s == nil || s.ledger == nil || s.conversations == nil || lifetime == nil || resourceID == "" {
		return nil, seam.WorkProducerIdentity{}, fmt.Errorf("teams: delivery producer authority unavailable")
	}
	s.mu.Lock()
	rec, ok := s.dels[string(resourceID)]
	if !ok {
		s.mu.Unlock()
		return nil, seam.WorkProducerIdentity{}, fmt.Errorf("teams: delivery %q is not known to this process", resourceID)
	}
	sender, target := rec.m.SenderID, s.targets[string(resourceID)]
	var targetAgent, conversationID string
	for _, item := range rec.ds {
		if item.DeliveryID == string(resourceID) {
			targetAgent, conversationID = item.TargetAgentID, item.ConversationID
		}
	}
	s.mu.Unlock()
	identity := seam.WorkProducerIdentity{Kind: teamsDeliveryProducerKind, ResourceID: resourceID, PrincipalID: seam.OpaqueID(sender), StandingAgentID: seam.OpaqueID(targetAgent), ConversationID: seam.OpaqueID(conversationID)}
	if err := validateDeliveryResource(sender, targetAgent, conversationID, target, identity); err != nil {
		return nil, seam.WorkProducerIdentity{}, fmt.Errorf("teams: delivery target is unavailable")
	}
	producer, err := s.conversations.NewWorkProducer(lifetime, identity, s.deliveryValidator(identity))
	return producer, identity, err
}

func (s *Store) deliveryValidator(identity seam.WorkProducerIdentity) conversation.WorkProducerValidator {
	return func(_ context.Context, _ *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if revision != teamsDeliveryRevision || got != identity {
			return fmt.Errorf("teams: delivery producer revision or identity changed")
		}
		s.mu.Lock()
		rec, ok := s.dels[string(identity.ResourceID)]
		if !ok {
			s.mu.Unlock()
			return fmt.Errorf("teams: delivery resource is missing")
		}
		sender, target := rec.m.SenderID, s.targets[string(identity.ResourceID)]
		var targetAgent, conversationID string
		for _, item := range rec.ds {
			if item.DeliveryID == string(identity.ResourceID) {
				targetAgent, conversationID = item.TargetAgentID, item.ConversationID
			}
		}
		s.mu.Unlock()
		return validateDeliveryResource(sender, targetAgent, conversationID, target, identity)
	}
}

func validateDeliveryResource(sender, targetAgent, conversationID string, target *DeliveryTarget, identity seam.WorkProducerIdentity) error {
	if identity.Kind != teamsDeliveryProducerKind || sender != string(identity.PrincipalID) || targetAgent != string(identity.StandingAgentID) || conversationID != string(identity.ConversationID) {
		return fmt.Errorf("teams: delivery resource identity changed")
	}
	if target == nil || !target.Valid() || !target.AdmissionSelectionValid() || target.StandingAgentID != targetAgent || target.ConversationID != conversationID {
		return fmt.Errorf("teams: delivery target evidence is invalid")
	}
	return nil
}
