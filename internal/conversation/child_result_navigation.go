package conversation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadChildResultNavigation authorizes a host's request against the durable
// publication. It never trusts a transcript payload as an authority source.
func (s *Store) ReadChildResultNavigation(ctx context.Context, request seam.ChildResultNavigationRequest) (seam.ChildResultNavigation, error) {
	var out seam.ChildResultNavigation
	if s == nil || s.ledger == nil || request.Endpoint.EndpointID == "" || request.Endpoint.Generation <= 0 || request.Endpoint.PrincipalID == "" || request.Endpoint.HostID == "" || !boundedIdentity(string(request.ResultID), 512) || !boundedIdentity(string(request.ParentConversationID), 512) || !boundedIdentity(string(request.ParentMessageID), 512) {
		return out, admissionProtocol("child_navigation_identity", "The child result navigation identity is invalid.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if err = requireEndpointTx(ctx, tx, request.Endpoint); err != nil {
		return out, err
	}
	producer, err := navigationProducerTx(ctx, tx, s, request.ResultID)
	if err != nil {
		return out, err
	}
	if producer.identity.PrincipalID != request.Endpoint.PrincipalID {
		return out, admissionProtocol("child_navigation_principal", "The published child result belongs to another host principal.")
	}
	obs, err := readChildResultTx(ctx, tx, producer, request.ResultID)
	if err != nil {
		return out, err
	}
	publication, err := s.readChildPublicationTx(ctx, tx, producer, request.ResultID)
	if err != nil {
		return out, err
	}
	if publication.ResultID != obs.ResultID || publication.ResultReceiptID != obs.ReceiptID ||
		publication.Wake.Source.ConversationID != obs.Parent.ConversationID || publication.Wake.Source.StandingAgentID != obs.Parent.StandingAgentID || publication.Wake.Destination.StandingAgentID != obs.Parent.StandingAgentID {
		return out, admissionProtocol("child_navigation_association", "The child result publication does not match its immutable observation.")
	}
	parentMessage, parentErr := s.parentWakeMessageID(ctx, tx, producer, publication.Wake.WorkOriginID)
	if parentErr != nil {
		return out, parentErr
	}
	if request.ParentConversationID != publication.Wake.Destination.ConversationID || request.ParentMessageID != parentMessage {
		return out, admissionProtocol("child_navigation_parent", "The published child result is not attached to the requested parent message.")
	}
	return seam.ChildResultNavigation{SchemaVersion: seam.ChildResultNavigationSchema, ResultID: obs.ResultID, ResultReceiptID: obs.ReceiptID, ChildWorkOriginID: obs.ChildWorkOriginID, Child: obs.Child, Parent: obs.Parent, ParentMessageID: parentMessage, SourceOperationID: obs.Source.OperationID, SourceReceiptID: obs.Source.ReceiptID, OriginalOperationID: obs.OriginalOperationID, Publication: publication}, nil
}

func (s *Store) ReadChildResultObservation(ctx context.Context, request seam.ChildResultObservationRequest) (seam.ChildResultObservation, error) {
	var out seam.ChildResultObservation
	if s == nil || s.ledger == nil || request.Endpoint.EndpointID == "" || request.Endpoint.Generation <= 0 || request.Endpoint.PrincipalID == "" || request.Endpoint.HostID == "" || !boundedIdentity(string(request.ResultID), 512) {
		return out, admissionProtocol("child_observation_identity", "The child result observation identity is invalid.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if err = requireEndpointTx(ctx, tx, request.Endpoint); err != nil {
		return out, err
	}
	producer, err := navigationProducerTx(ctx, tx, s, request.ResultID)
	if err != nil {
		return out, err
	}
	if producer.identity.PrincipalID != request.Endpoint.PrincipalID {
		return out, admissionProtocol("child_observation_principal", "The child result belongs to another host principal.")
	}
	return readChildResultTx(ctx, tx, producer, request.ResultID)
}

func (s *Store) parentWakeMessageID(ctx context.Context, q catalogReader, producer *WorkProducer, origin seam.OpaqueID) (seam.OpaqueID, error) {
	delivery, err := readInboxWakeTx(ctx, q, producer, origin, producer.store.transcriptFiles)
	if err != nil {
		return "", err
	}
	if delivery.Accepted == nil {
		return "", conversationMissing("child_navigation_parent_not_admitted")
	}
	return delivery.Accepted.MessageID, nil
}

func navigationProducerTx(ctx context.Context, q catalogReader, s *Store, resultID seam.OpaqueID) (*WorkProducer, error) {
	var origin, originKind string
	if err := q.QueryRow(ctx, `SELECT child_work_origin_id FROM child_result_observations WHERE result_id=?`, string(resultID)).Scan(&origin); errors.Is(err, sql.ErrNoRows) {
		return nil, conversationMissing("child_result_missing")
	} else if err != nil {
		return nil, err
	}
	var identity seam.WorkProducerIdentity
	var kind, resource, principal, standing, conversation string
	if err := q.QueryRow(ctx, `SELECT producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,origin_kind FROM work_origins WHERE work_origin_id=?`, origin).Scan(&kind, &resource, &principal, &standing, &conversation, &originKind); err != nil {
		return nil, err
	}
	if originKind != "child" {
		return nil, admissionProtocol("child_navigation_origin", "The published result is not owned by a child origin.")
	}
	identity = seam.WorkProducerIdentity{Kind: kind, ResourceID: seam.OpaqueID(resource), PrincipalID: seam.OpaqueID(principal), StandingAgentID: seam.OpaqueID(standing), ConversationID: seam.OpaqueID(conversation)}
	if !validProducerIdentity(identity) {
		return nil, admissionProtocol("child_navigation_producer", "The child result producer identity is invalid.")
	}
	key, err := producerKey(identity)
	if err != nil {
		return nil, err
	}
	var saved string
	if err = q.QueryRow(ctx, `SELECT producer_key FROM child_result_observations WHERE result_id=?`, string(resultID)).Scan(&saved); err != nil {
		return nil, err
	}
	if key != saved {
		return nil, admissionProtocol("child_navigation_producer", "The child result producer association is invalid.")
	}
	return &WorkProducer{store: s, lifetime: context.Background(), identity: identity, validator: func(context.Context, *ledger.WriteTx, seam.WorkProducerIdentity, int64) error { return nil }}, nil
}
