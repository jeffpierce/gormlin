package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const MessageWorkProducerKind = seam.MessageWorkProducerKind

// OpenMessageWorkProducer reconstructs the real accepted parent operation as
// an owning resource. Only trusted host code supplies operationID; no page port
// constructs this capability. Its resource revision is immutable revision 1.
func (s *Store) OpenMessageWorkProducer(ctx, lifetime context.Context, operationID seam.OpaqueID) (*WorkProducer, seam.WorkProducerIdentity, seam.Accepted, error) {
	var identity seam.WorkProducerIdentity
	var accepted seam.Accepted
	if !boundedIdentity(string(operationID), 512) {
		return nil, identity, accepted, producerUnavailable("message_producer_operation")
	}
	identity, accepted, err := readMessageWorkResource(ctx, nil, operationID)
	if err != nil {
		return nil, identity, accepted, err
	}
	validator := func(ctx context.Context, _ *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if revision != 1 || got != identity {
			return producerUnavailable("message_producer_revision")
		}
		actual, _, err := readMessageWorkResource(ctx, nil, operationID)
		if err != nil {
			return err
		}
		if actual != got {
			return producerUnavailable("message_producer_identity")
		}
		return nil
	}
	producer, err := s.NewWorkProducer(lifetime, identity, validator)
	return producer, identity, accepted, err
}

func readMessageWorkResource(ctx context.Context, _ catalogReader, operationID seam.OpaqueID) (identity seam.WorkProducerIdentity, accepted seam.Accepted, err error) {
	in, ok := dispatchIntentFor(string(operationID))
	if !ok {
		return identity, accepted, producerUnavailable("message_producer_operation_unknown")
	}
	conversationID, commandID, headID, generation := seam.OpaqueID(in.ConversationID), seam.OpaqueID(in.CommandID), seam.OpaqueID(in.ExpectedHeadID), int(in.ExpectedGeneration)
	raw, originRaw := in.AcceptedJSON, in.OriginJSON
	if len(raw) > maxJournalPayload || len(originRaw) > maxJournalPayload {
		return identity, accepted, admissionProtocol("message_producer_bounds", "The parent acceptance exceeds its read bound.")
	}
	if json.Unmarshal([]byte(raw), &accepted) != nil || accepted.SchemaVersion != seam.SchemaAccepted || accepted.State != seam.AcceptanceAccepted || accepted.OperationID != operationID || accepted.CommandID != commandID || accepted.ConversationID != conversationID || accepted.ConversationHeadID != headID || accepted.ExpectedConversationGeneration != generation || accepted.ReceiptID == "" || accepted.MessageID == "" {
		return identity, accepted, admissionProtocol("message_producer_acceptance", "The parent acceptance is inconsistent.")
	}
	var origin struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if json.Unmarshal([]byte(originRaw), &origin) != nil || origin.Origin == nil || origin.Origin.ConversationID != conversationID || origin.Endpoint.EndpointID == "" || origin.Endpoint.Generation <= 0 || origin.Endpoint.PrincipalID == "" {
		return identity, accepted, admissionProtocol("message_producer_origin", "The parent provenance is inconsistent.")
	}
	if origin.Origin.Kind != "local-gui" && origin.Origin.Kind != "work" {
		return identity, accepted, producerUnavailable("message_producer_origin_kind")
	}
	principal, err := conversationPrincipalID(ctx)
	if err != nil {
		return identity, accepted, err
	}
	files, err := settledFiles()
	if err != nil {
		return identity, accepted, err
	}
	var root ConversationRoot
	if _, err = files.ReadFact(ctx, in.ConversationID, factRoot, &root); err != nil {
		return identity, accepted, err
	}
	standing := seam.OpaqueID(root.StandingAgentID)
	if principal != origin.Endpoint.PrincipalID || standing != accepted.StandingAgentID {
		return identity, accepted, producerUnavailable("message_producer_scope")
	}
	identity = seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: operationID, PrincipalID: principal, StandingAgentID: standing, ConversationID: conversationID}
	return identity, accepted, nil
}

// OpenChildMessageProducer grants inspection/control to a later accepted turn
// in the SAME parent conversation and principal; it restores the child's
// original producer resource, never the new calling operation as owner.
func (s *Store) OpenChildMessageProducer(ctx, lifetime context.Context, callerOperation, originID seam.OpaqueID) (*WorkProducer, seam.WorkProducerIdentity, error) {
	_, caller, _, err := s.OpenMessageWorkProducer(ctx, lifetime, callerOperation)
	if err != nil {
		return nil, seam.WorkProducerIdentity{}, err
	}
	if !boundedIdentity(string(originID), 512) {
		return nil, seam.WorkProducerIdentity{}, producerUnavailable("child_origin_identity")
	}
	wanted, kind, err := readWorkOriginProducer(ctx, originID)
	if err != nil {
		return nil, wanted, err
	}
	if kind != "child" || wanted.Kind != MessageWorkProducerKind || wanted.PrincipalID != caller.PrincipalID || wanted.ConversationID != caller.ConversationID || wanted.StandingAgentID != caller.StandingAgentID {
		return nil, wanted, producerUnavailable("child_parent_scope")
	}
	producer, actual, _, err := s.OpenMessageWorkProducer(ctx, lifetime, wanted.ResourceID)
	if err != nil {
		return nil, wanted, err
	}
	if actual != wanted {
		return nil, wanted, producerUnavailable("child_producer_identity")
	}
	return producer, wanted, nil
}

// ReadMessageWorkOrigin returns the exact accepted work origin attached to a
// message operation. Trusted host continuations use it to preserve parent
// provenance; callers cannot mint this identity from page JSON.
func (s *Store) ReadMessageWorkOrigin(_ context.Context, operationID seam.OpaqueID) (seam.OpaqueID, error) {
	in, ok := dispatchIntentFor(string(operationID))
	if !ok {
		return "", errors.New("conversation: message operation is not in process")
	}
	var origin struct {
		Origin *seam.AcceptedOrigin `json:"origin"`
	}
	if err := json.Unmarshal([]byte(in.OriginJSON), &origin); err != nil || origin.Origin == nil || origin.Origin.Work == nil || origin.Origin.Work.WorkOriginID == "" {
		return "", errors.New("conversation: message operation has no accepted work origin")
	}
	return origin.Origin.Work.WorkOriginID, nil
}
