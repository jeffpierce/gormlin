package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadChildResultNavigation authorizes a host's request against the publication
// this process made. It never trusts a transcript payload as an authority source.
func (s *Store) ReadChildResultNavigation(ctx context.Context, request seam.ChildResultNavigationRequest) (seam.ChildResultNavigation, error) {
	var out seam.ChildResultNavigation
	if s == nil || s.ledger == nil || request.Endpoint.EndpointID == "" || request.Endpoint.Generation <= 0 || request.Endpoint.PrincipalID == "" || request.Endpoint.HostID == "" || !boundedIdentity(string(request.ResultID), 512) || !boundedIdentity(string(request.ParentConversationID), 512) || !boundedIdentity(string(request.ParentMessageID), 512) {
		return out, admissionProtocol("child_navigation_identity", "The child result navigation identity is invalid.")
	}
	if err := requireEndpointTx(ctx, nil, request.Endpoint); err != nil {
		return out, err
	}
	producer, err := s.navigationProducer(request.ResultID)
	if err != nil {
		return out, err
	}
	if producer.identity.PrincipalID != request.Endpoint.PrincipalID {
		return out, admissionProtocol("child_navigation_principal", "The published child result belongs to another host principal.")
	}
	obs, err := readChildResultTx(ctx, nil, producer, request.ResultID)
	if err != nil {
		return out, err
	}
	publication, err := s.readChildPublicationTx(ctx, nil, producer, request.ResultID)
	if err != nil {
		return out, err
	}
	if publication.ResultID != obs.ResultID || publication.ResultReceiptID != obs.ReceiptID ||
		publication.Wake.Source.ConversationID != obs.Parent.ConversationID || publication.Wake.Source.StandingAgentID != obs.Parent.StandingAgentID || publication.Wake.Destination.StandingAgentID != obs.Parent.StandingAgentID {
		return out, admissionProtocol("child_navigation_association", "The child result publication does not match its observation.")
	}
	parentMessage, parentErr := s.parentWakeMessageID(ctx, nil, producer, publication.Wake.WorkOriginID)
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
	if err := requireEndpointTx(ctx, nil, request.Endpoint); err != nil {
		return out, err
	}
	producer, err := s.navigationProducer(request.ResultID)
	if err != nil {
		return out, err
	}
	if producer.identity.PrincipalID != request.Endpoint.PrincipalID {
		return out, admissionProtocol("child_observation_principal", "The child result belongs to another host principal.")
	}
	return readChildResultTx(ctx, nil, producer, request.ResultID)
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

// navigationProducer rebuilds the producer scope of the child that captured a
// result, from the result and the child's admission.
func (s *Store) navigationProducer(resultID seam.OpaqueID) (*WorkProducer, error) {
	st, err := s.children()
	if err != nil {
		return nil, err
	}
	st.mu.Lock()
	obs, ok := st.results[resultID]
	rec, known := st.origins[obs.ChildWorkOriginID]
	st.mu.Unlock()
	if !ok {
		return nil, conversationMissing("child_result_missing")
	}
	if !known {
		return nil, admissionProtocol("child_navigation_origin", "The published result is not owned by a child origin.")
	}
	identity := rec.Admission.Producer
	if !validProducerIdentity(identity) || obs.Producer != identity {
		return nil, admissionProtocol("child_navigation_producer", "The child result producer identity is invalid.")
	}
	return &WorkProducer{store: s, lifetime: context.Background(), identity: identity, validator: func(context.Context, *ledger.WriteTx, seam.WorkProducerIdentity, int64) error { return nil }}, nil
}
