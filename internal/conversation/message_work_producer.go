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
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, identity, accepted, err
	}
	identity, accepted, err = readMessageWorkResource(ctx, tx, operationID)
	tx.Close()
	if err != nil {
		return nil, identity, accepted, err
	}
	validator := func(ctx context.Context, tx *ledger.WriteTx, got seam.WorkProducerIdentity, revision int64) error {
		if revision != 1 || got != identity {
			return producerUnavailable("message_producer_revision")
		}
		actual, _, err := readMessageWorkResource(ctx, tx, operationID)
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

func readMessageWorkResource(ctx context.Context, q catalogReader, operationID seam.OpaqueID) (identity seam.WorkProducerIdentity, accepted seam.Accepted, err error) {
	var raw, originRaw string
	var conversationID, commandID, headID seam.OpaqueID
	var generation int
	err = q.QueryRow(ctx, `SELECT conversation_id,command_id,expected_head_id,expected_generation,accepted_json,origin_json FROM dispatch_intents WHERE operation_id=?`, operationID).Scan(&conversationID, &commandID, &headID, &generation, &raw, &originRaw)
	if err != nil {
		return identity, accepted, err
	}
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
	var principal, standing seam.OpaqueID
	if err = q.QueryRow(ctx, "SELECT principal_id FROM conversation_principals WHERE singleton=1").Scan(&principal); err != nil {
		return identity, accepted, err
	}
	if err = q.QueryRow(ctx, "SELECT standing_agent_id FROM conversations WHERE conversation_id=?", conversationID).Scan(&standing); err != nil {
		return identity, accepted, err
	}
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
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, seam.WorkProducerIdentity{}, err
	}
	var wanted seam.WorkProducerIdentity
	var kind string
	err = tx.QueryRow(ctx, "SELECT producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,origin_kind FROM work_origins WHERE work_origin_id=?", originID).Scan(&wanted.Kind, &wanted.ResourceID, &wanted.PrincipalID, &wanted.StandingAgentID, &wanted.ConversationID, &kind)
	tx.Close()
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
func (s *Store) ReadMessageWorkOrigin(ctx context.Context, operationID seam.OpaqueID) (seam.OpaqueID, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Close()
	var raw string
	if err := tx.QueryRow(ctx, "SELECT origin_json FROM dispatch_intents WHERE operation_id=?", string(operationID)).Scan(&raw); err != nil {
		return "", err
	}
	var origin struct {
		Origin *seam.AcceptedOrigin `json:"origin"`
	}
	if err := json.Unmarshal([]byte(raw), &origin); err != nil || origin.Origin == nil || origin.Origin.Work == nil || origin.Origin.Work.WorkOriginID == "" {
		return "", errors.New("conversation: message operation has no accepted work origin")
	}
	return origin.Origin.Work.WorkOriginID, nil
}
