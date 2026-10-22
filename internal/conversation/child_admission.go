package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type canonicalAttachment struct {
	Endpoint           seam.SurfaceEndpoint `json:"endpoint"`
	AttachmentID       seam.OpaqueID        `json:"attachment_id"`
	AttachmentRevision int64                `json:"attachment_revision"`
	ConversationID     seam.OpaqueID        `json:"conversation_id"`
}

// canonicalChildCommand makes host-stamped attachment fields part of the
// digest even though AttachmentCoordinate deliberately hides Endpoint on the
// ordinary wire shape.
type canonicalChildCommand struct {
	seam.ChildCreateCommand
	OriginalAttachment *canonicalAttachment `json:"original_attachment,omitempty"`
}

func canonicalizeChildCommand(cmd seam.ChildCreateCommand) (seam.ChildCreateCommand, []byte, string, error) {
	canonical := canonicalChildCommandFrom(cmd)
	body, err := json.Marshal(canonical)
	if err != nil {
		return seam.ChildCreateCommand{}, nil, "", admissionProtocol("command_encoding", "The child command could not be encoded.")
	}
	if len(body) > seam.MaxWorkCommandBytes {
		return seam.ChildCreateCommand{}, nil, "", admissionProtocol("command_bounds", "The child command exceeds the bounded admission size.")
	}
	var normalized canonicalChildCommand
	if err := json.Unmarshal(body, &normalized); err != nil {
		return seam.ChildCreateCommand{}, nil, "", admissionProtocol("command_encoding", "The child command could not be normalized.")
	}
	frozen := normalized.toCommand()
	if err := validateChildShape(frozen); err != nil {
		return seam.ChildCreateCommand{}, nil, "", err
	}
	sum := sha256.Sum256(body)
	return frozen, body, hex.EncodeToString(sum[:]), nil
}

func canonicalChildCommandFrom(cmd seam.ChildCreateCommand) canonicalChildCommand {
	var attachment *canonicalAttachment
	if cmd.OriginalAttachment != nil {
		a := cmd.OriginalAttachment
		attachment = &canonicalAttachment{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID,
			AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
	}
	return canonicalChildCommand{ChildCreateCommand: cmd, OriginalAttachment: attachment}
}

func (c canonicalChildCommand) toCommand() seam.ChildCreateCommand {
	var attachment *seam.AttachmentCoordinate
	if c.OriginalAttachment != nil {
		a := c.OriginalAttachment
		attachment = &seam.AttachmentCoordinate{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID,
			AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
	}
	out := c.ChildCreateCommand
	out.OriginalAttachment = attachment
	return out
}

func validateChildShape(cmd seam.ChildCreateCommand) error {
	ids := []seam.OpaqueID{cmd.CommandID, parentOriginValue(cmd), cmd.Source.ConversationID,
		cmd.Source.StandingAgentID, cmd.Source.HeadID, cmd.Destination.ConversationID,
		cmd.Destination.StandingAgentID, cmd.Destination.HeadID, cmd.ChildStandingAgentID,
		cmd.Binding.ModelBindingID, cmd.Binding.AccountID, cmd.Binding.RouteInstanceID,
		cmd.Binding.RouteTypeID, seam.OpaqueID(cmd.Binding.CredentialReferenceID), cmd.Binding.CredentialSourceID,
		cmd.Binding.BillingLaneID}
	for _, id := range ids {
		if id != "" && (!utf8.ValidString(string(id)) || len(id) > 512) {
			return admissionProtocol("identity_shape", "The child command contains an invalid identity.")
		}
	}
	if cmd.ParentWorkOriginID != nil && !boundedIdentity(string(*cmd.ParentWorkOriginID), 512) {
		return admissionProtocol("parent_origin_shape", "The parent work origin identity is invalid.")
	}
	if cmd.CommandID == "" || cmd.ProducerRevision <= 0 || cmd.ExpectedConfigRevision == 0 ||
		cmd.Source.ConversationID == "" || cmd.Destination.ConversationID == "" ||
		cmd.Source.StandingAgentID == "" || cmd.Destination.StandingAgentID == "" ||
		cmd.Source.HeadID == "" || cmd.Destination.HeadID == "" || cmd.ChildStandingAgentID == "" ||
		cmd.Source.Generation < 0 || cmd.Destination.Generation < 0 ||
		invalidChildSelection(cmd) {
		return admissionProtocol("command_shape", "The child command is incomplete or invalid.")
	}
	if !utf8.ValidString(cmd.Title) || utf8.RuneCountInString(cmd.Title) > 200 {
		return admissionProtocol("title_shape", "The child title is invalid.")
	}
	if cmd.Upstream != nil {
		if !boundedIdentity(string(cmd.Upstream.RunID), 512) || !boundedIdentity(string(cmd.Upstream.TaskID), 512) || !boundedIdentity(string(cmd.Upstream.AttemptID), 512) {
			return admissionProtocol("upstream_partial", "The upstream work coordinate must be complete.")
		}
	}
	if cmd.OriginalAttachment != nil {
		a := cmd.OriginalAttachment
		if !boundedIdentity(string(a.AttachmentID), 512) || a.AttachmentRevision <= 0 || !boundedIdentity(string(a.ConversationID), 512) ||
			!boundedIdentity(string(a.Endpoint.EndpointID), 512) || a.Endpoint.Generation <= 0 || !boundedIdentity(string(a.Endpoint.PrincipalID), 512) || !boundedIdentity(string(a.Endpoint.HostID), 512) {
			return admissionProtocol("attachment_shape", "The original attachment coordinate is incomplete.")
		}
	}
	return nil
}

func invalidChildSelection(cmd seam.ChildCreateCommand) bool {
	if cmd.RouteModel != nil {
		r := cmd.RouteModel.RouteModelIntent
		return !validWorkRouteSelection(r) || !cmd.RouteModel.ProvenanceValid() || cmd.Binding != (seam.WorkBindingIntent{}) ||
			!boundedIdentity(string(r.AccountID), 512) || !boundedIdentity(string(r.RouteInstanceID), 512) || !boundedIdentity(string(r.RouteTypeID), 512) ||
			(r.CredentialReference != "" && !boundedIdentity(string(r.CredentialReference), 512)) || !boundedIdentity(string(r.BillingLaneID), 512) ||
			(r.ObservationID != "" && !boundedIdentity(string(r.ObservationID), 512)) ||
			!boundedIdentity(r.VendorModelID, 512)
	}
	b := cmd.Binding
	return b.ModelBindingID == "" || b.AccountID == "" || b.RouteInstanceID == "" || b.RouteTypeID == "" ||
		b.VendorModelID == "" || !utf8.ValidString(b.VendorModelID) || len(b.VendorModelID) > 512 || !b.ExecutionMode.Valid() ||
		b.CredentialReferenceID == "" || b.CredentialSourceID == "" || b.BillingLaneID == ""
}

func parentOriginValue(c seam.ChildCreateCommand) seam.OpaqueID {
	if c.ParentWorkOriginID == nil {
		return ""
	}
	return *c.ParentWorkOriginID
}

func (s *Store) admitChild(ctx context.Context, producer *WorkProducer, input seam.ChildCreateCommand, parentBinding *seam.WorkBindingIntent, parentRouteModel *seam.RouteModelCoordinate, hooks ...ChildAdmissionCommitHook) (out seam.ChildAdmission, err error) {
	defer func() {
		if err != nil && s != nil && s.log != nil {
			s.log.Warn("conversation: child admission refused", "module", "conversation", "command_id", safeLogID(input.CommandID),
				"producer_revision", input.ProducerRevision, "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err), "outcome", "refused")
		}
	}()
	if producer == nil || s == nil || s.ledger == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if len(hooks) > 1 {
		return out, admissionProtocol("child_commit_hook_count", "Child admission accepts at most one host commit hook.")
	}
	preparedSelection, err := s.PrepareChildAdmission(ctx, input)
	if err != nil {
		return out, err
	}
	prepared := preparedSelection.inner
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out, err = s.admitChildPreparedTx(ctx, tx, producer, prepared, parentBinding, parentRouteModel)
	if err != nil {
		return out, err
	}
	if len(hooks) == 1 && hooks[0] != nil {
		if err = hooks[0](ctx, tx, out); err != nil {
			return out, err
		}
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	if s.log != nil {
		s.log.Info("conversation: child admission committed", "module", "conversation", "receipt", true,
			"work_origin_id", out.WorkOriginID, "command_id", out.CommandID, "operation_id", out.OperationID,
			"source_conversation_id", out.Source.ConversationID, "child_conversation_id", out.Child.ConversationID,
			"catalog_revision", out.CatalogRevision, "execution_enrolled", parentBinding != nil || parentRouteModel != nil)
	}
	return out, nil
}
