package teams

import (
	"context"
	"database/sql"
	"encoding/json"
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

func (s *Store) admitDeliveryWakeTx(ctx context.Context, tx *ledger.WriteTx, message Message, delivery Delivery) (seam.WakeAdmission, error) {
	var wake seam.WakeAdmission
	if s.conversations == nil {
		return wake, fmt.Errorf("teams: conversation work authority unavailable")
	}
	if delivery.Target == nil || !delivery.Target.Valid() {
		return wake, ErrTargetUnavailable
	}
	binding, legacy := delivery.Target.AdmissionBinding()
	route, current := delivery.Target.AdmissionRouteModel()
	if legacy == current {
		return wake, fmt.Errorf("teams: delivery provider selection is unavailable or ambiguous")
	}
	target := deliveryCoordinate(*delivery.Target)
	identity := seam.WorkProducerIdentity{Kind: teamsDeliveryProducerKind, ResourceID: seam.OpaqueID(delivery.DeliveryID), PrincipalID: seam.OpaqueID(message.SenderID), StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
	producer, err := s.deliveryProducerTx(ctx, tx, identity)
	if err != nil {
		return wake, err
	}
	command := seam.WakeCreateCommand{CommandID: seam.OpaqueID(delivery.DeliveryID), ProducerRevision: teamsDeliveryRevision, Source: target, Destination: target, Binding: binding, RouteModel: route, ExpectedConfigRevision: delivery.Target.ExpectedConfigRevision, Input: seam.TextContent(message.Body), InboxOrigin: "agent", InboxSourceRef: teamsInboxSourceRef(message.SenderID, delivery.DeliveryID)}
	return s.conversations.AdmitInboxWakeTx(ctx, tx, producer, command)
}

func teamsInboxSourceRef(senderID, deliveryID string) string {
	return "Teams sender " + senderID + " delivery " + deliveryID
}

func (s *Store) linkDeliveryWakeTx(ctx context.Context, tx *ledger.WriteTx, deliveryID string, wake seam.WakeAdmission) error {
	result, err := tx.Exec(ctx, `UPDATE teams_deliveries SET work_origin_id=?,enrollment_sequence=NULL,producer_revision=? WHERE delivery_id=? AND state='pending' AND work_origin_id IS NULL`, wake.WorkOriginID, wake.ProducerRevision, deliveryID)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return fmt.Errorf("teams: delivery work origin linkage was not retained")
	}
	return nil
}

func (s *Store) deliveryProducerTx(ctx context.Context, tx *ledger.WriteTx, identity seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
	if s == nil || s.ledger == nil || s.conversations == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return nil, fmt.Errorf("teams: delivery producer authority unavailable")
	}
	return s.conversations.NewWorkProducer(ctx, identity, s.deliveryValidator(identity))
}

func (s *Store) OpenProducer(ctx, lifetime context.Context, resourceID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	if s == nil || s.ledger == nil || s.conversations == nil || lifetime == nil || resourceID == "" {
		return nil, seam.WorkProducerIdentity{}, fmt.Errorf("teams: delivery producer authority unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, seam.WorkProducerIdentity{}, err
	}
	defer tx.Close()
	var sender, targetAgent, conversationID, targetJSON string
	err = tx.QueryRow(ctx, `SELECT m.sender_id,d.target_agent_id,COALESCE(d.conversation_id,''),COALESCE(d.target_json,'')
 FROM teams_deliveries d JOIN teams_messages m ON m.message_id=d.message_id WHERE d.delivery_id=?`, string(resourceID)).Scan(&sender, &targetAgent, &conversationID, &targetJSON)
	if err != nil {
		return nil, seam.WorkProducerIdentity{}, err
	}
	identity := seam.WorkProducerIdentity{Kind: teamsDeliveryProducerKind, ResourceID: resourceID, PrincipalID: seam.OpaqueID(sender), StandingAgentID: seam.OpaqueID(targetAgent), ConversationID: seam.OpaqueID(conversationID)}
	if err := validateDeliveryResource(sender, targetAgent, conversationID, targetJSON, identity); err != nil {
		return nil, seam.WorkProducerIdentity{}, fmt.Errorf("teams: delivery target is unavailable")
	}
	producer, err := s.conversations.NewWorkProducer(lifetime, identity, s.deliveryValidator(identity))
	return producer, identity, err
}

func (s *Store) deliveryValidator(identity seam.WorkProducerIdentity) conversation.WorkProducerValidator {
	return func(ctx context.Context, tx *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if revision != teamsDeliveryRevision || got != identity {
			return fmt.Errorf("teams: delivery producer revision or identity changed")
		}
		var sender, targetAgent, conversationID, targetJSON string
		err := tx.QueryRow(ctx, `SELECT m.sender_id,d.target_agent_id,COALESCE(d.conversation_id,''),COALESCE(d.target_json,'') FROM teams_deliveries d JOIN teams_messages m ON m.message_id=d.message_id WHERE d.delivery_id=?`, string(identity.ResourceID)).Scan(&sender, &targetAgent, &conversationID, &targetJSON)
		if err == sql.ErrNoRows {
			return fmt.Errorf("teams: delivery resource is missing")
		}
		if err != nil {
			return err
		}
		return validateDeliveryResource(sender, targetAgent, conversationID, targetJSON, identity)
	}
}

func validateDeliveryResource(sender, targetAgent, conversationID, targetJSON string, identity seam.WorkProducerIdentity) error {
	if identity.Kind != teamsDeliveryProducerKind || sender != string(identity.PrincipalID) || targetAgent != string(identity.StandingAgentID) || conversationID != string(identity.ConversationID) {
		return fmt.Errorf("teams: delivery resource identity changed")
	}
	var target DeliveryTarget
	if json.Unmarshal([]byte(targetJSON), &target) != nil || !target.Valid() || !target.AdmissionSelectionValid() || target.StandingAgentID != targetAgent || target.ConversationID != conversationID {
		return fmt.Errorf("teams: delivery target evidence is invalid")
	}
	return nil
}
