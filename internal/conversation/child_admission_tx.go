package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type canonicalChildAdmission struct {
	cmd          seam.ChildCreateCommand
	acceptedJSON []byte
	digest       string
	agent        *config.PreparedStandingAgent
	agentErr     error
}

// PreparedChildAdmission may cross a caller-owned writer boundary. Its
// Palace definition is resolved before that writer and verified inside it.
type PreparedChildAdmission struct{ inner canonicalChildAdmission }

func (s *Store) PrepareChildAdmission(ctx context.Context, input seam.ChildCreateCommand) (PreparedChildAdmission, error) {
	prepared, err := prepareChildAdmission(input)
	if err != nil {
		return PreparedChildAdmission{}, err
	}
	prepared.agent, prepared.agentErr = s.prepareAgentDefinition(ctx, prepared.cmd.ExpectedConfigRevision, prepared.cmd.ChildStandingAgentID)
	// Carry a failed preparation through the writer's replay check. Exact
	// retries may still return their original receipt after Palace disappears.
	return PreparedChildAdmission{inner: prepared}, nil
}

func prepareChildAdmission(input seam.ChildCreateCommand) (canonicalChildAdmission, error) {
	cmd, acceptedJSON, digest, err := canonicalizeChildCommand(input)
	if err != nil {
		return canonicalChildAdmission{}, err
	}
	return canonicalChildAdmission{cmd: cmd, acceptedJSON: acceptedJSON, digest: digest}, nil
}

func (s *Store) admitChildTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, input seam.ChildCreateCommand, parentBinding *seam.WorkBindingIntent) (seam.ChildAdmission, error) {
	if s == nil || s.ledger == nil {
		return seam.ChildAdmission{}, admissionProtocol("store_unavailable", "The conversation store is unavailable.")
	}
	prepared, err := prepareChildAdmission(input)
	if err != nil {
		return seam.ChildAdmission{}, err
	}
	return s.admitChildPreparedTx(ctx, nil, producer, prepared, parentBinding, nil)
}

func (s *Store) admitChildPreparedTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, prepared canonicalChildAdmission, parentBinding *seam.WorkBindingIntent, parentRouteModel *seam.RouteModelCoordinate) (out seam.ChildAdmission, err error) {
	if s == nil || s.ledger == nil {
		return out, admissionProtocol("store_unavailable", "The conversation store is unavailable.")
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	cmd, acceptedJSON, digest := prepared.cmd, prepared.acceptedJSON, prepared.digest
	if cmd.RouteModel == nil && s.workBindingValidator == nil {
		return out, configAdmissionError("binding_validator_missing", "The work binding authority is not configured.")
	}
	if err = producer.lifetime.Err(); err != nil {
		return out, producerUnavailable("producer_capability_ended")
	}
	if err = producer.validator(ctx, nil, producer.identity, cmd.ProducerRevision); err != nil {
		return out, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The producer resource is unavailable.")
	}
	if err = producer.lifetime.Err(); err != nil {
		return out, producerUnavailable("producer_capability_ended")
	}
	if err = validateProducerParent(ctx, producer.identity, cmd); err != nil {
		return out, err
	}
	if err = validateStandingAgent(ctx, cmd.ChildStandingAgentID); err != nil {
		return out, err
	}
	if _, err = s.children(); err != nil {
		return out, err
	}
	if err = validateParentOrigin(ctx, nil, cmd.ParentWorkOriginID, cmd.Destination); err != nil {
		return out, err
	}
	if cmd.OriginalAttachment != nil {
		attachment := cmd.OriginalAttachment
		if attachment.ConversationID != cmd.Source.ConversationID {
			return out, attachmentRefusal("attachment_parent_mismatch")
		}
		if _, err = validateAttachmentTx(ctx, nil, *attachment); err != nil {
			return out, err
		}
	}
	if err = s.validateWorkSelectionTx(ctx, nil, cmd.ExpectedConfigRevision, cmd.Binding, cmd.RouteModel); err != nil {
		return out, typedAdmissionError(err, seam.CodeConfigInvalid, seam.PhaseValidation, "selection_refused", "The requested work route and model are not available.")
	}
	if err = producer.lifetime.Err(); err != nil {
		return out, producerUnavailable("producer_capability_ended")
	}
	if prepared.agentErr != nil {
		return out, prepared.agentErr
	}
	if err = s.validateChildDefinition(ctx, nil, cmd.ExpectedConfigRevision, cmd.ChildStandingAgentID, prepared.agent); err != nil {
		return out, err
	}
	rootID, err := parentRootTx(ctx, nil, cmd.Source.ConversationID)
	if err != nil {
		return out, err
	}
	title := strings.TrimSpace(cmd.Title)
	source := "explicit"
	if title == "" {
		title = "New conversation"
		source = "pending"
	}
	child, err := createRootWithTitleSourceTx(ctx, nil, cmd.ChildStandingAgentID, title, source)
	if err != nil {
		return out, err
	}
	if source == "pending" {
		if _, err = setPendingInputTitleTx(ctx, nil, child.ConversationID, cmd.Input); err != nil {
			return out, err
		}
	}
	if err = joinSetChildLineage(ctx, child.ConversationID, rootID, cmd.Source.ConversationID, cmd.Source.HeadID); err != nil {
		return out, err
	}
	var childAttachment *seam.ConversationAttachment
	if cmd.OriginalAttachment != nil {
		a, openErr := openAttachmentTx(ctx, nil, cmd.OriginalAttachment.Endpoint, child.ConversationID)
		if openErr != nil {
			return out, openErr
		}
		childAttachment = &a
	}
	created := time.Now().UTC()
	out = seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: seam.NewOpaqueID(),
		CommandID: cmd.CommandID, OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(),
		Producer: producer.identity, ProducerRevision: cmd.ProducerRevision, ParentWorkOriginID: cmd.ParentWorkOriginID,
		Source: cmd.Source, Destination: cmd.Destination, Child: child, RootConversationID: rootID,
		Binding: cmd.Binding, RouteModel: cmd.RouteModel, ConfigRevision: cmd.ExpectedConfigRevision, Attachment: childAttachment,
		Upstream: cmd.Upstream, RequestDigest: digest, CreatedAt: created}
	var accepted canonicalChildCommand
	if err = json.Unmarshal(acceptedJSON, &accepted); err != nil {
		return out, admissionProtocol("command_encoding", "The accepted child command could not be read back.")
	}
	if err = s.saveChildOrigin(childOriginRecord{Admission: out, Command: accepted}); err != nil {
		return out, err
	}
	if parentBinding != nil {
		if _, err = s.enrollWorkExecutionTx(ctx, nil, producer, seam.WorkExecutionEnroll{WorkOriginID: out.WorkOriginID, ProducerRevision: cmd.ProducerRevision, ExpectedConfigRevision: cmd.ExpectedConfigRevision, ParentBinding: parentBinding}); err != nil {
			s.settleChildJob(out.WorkOriginID, "failed", "execution enrollment refused: "+err.Error())
			return out, err
		}
	}
	if parentRouteModel != nil {
		if _, err = s.enrollWorkExecutionTx(ctx, nil, producer, seam.WorkExecutionEnroll{WorkOriginID: out.WorkOriginID, ProducerRevision: cmd.ProducerRevision, ExpectedConfigRevision: cmd.ExpectedConfigRevision, ParentRouteModel: parentRouteModel}); err != nil {
			s.settleChildJob(out.WorkOriginID, "failed", "execution enrollment refused: "+err.Error())
			return out, err
		}
	}
	return out, nil
}

func (s *Store) AdmitExecutableSelectionPreparedChildTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, prepared PreparedChildAdmission, parentBinding *seam.WorkBindingIntent, parentRouteModel *seam.RouteModelCoordinate) (seam.ChildAdmission, error) {
	if (parentBinding == nil) == (parentRouteModel == nil) {
		return seam.ChildAdmission{}, admissionProtocol("parent_selection", "Exactly one parent result selection is required.")
	}
	return s.admitChildPreparedTx(ctx, nil, producer, prepared.inner, parentBinding, parentRouteModel)
}

// AdmitExecutableRouteModelChildTx is the binding-free counterpart used by
// DAG route/model choices. The parent-result target is preserved separately
// from the child route, since a child may execute through another account.
func (s *Store) AdmitExecutableRouteModelChildTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, input seam.ChildCreateCommand, parent seam.RouteModelCoordinate) (seam.ChildAdmission, error) {
	if input.RouteModel == nil || !validWorkRouteSelection(parent.RouteModelIntent) || !parent.ProvenanceValid() {
		return seam.ChildAdmission{}, admissionProtocol("route_model_parent", "Child dispatch and parent result choices must both be explicit.")
	}
	if s == nil || s.ledger == nil {
		return seam.ChildAdmission{}, admissionProtocol("store_unavailable", "The conversation store is unavailable.")
	}
	prepared, err := prepareChildAdmission(input)
	if err != nil {
		return seam.ChildAdmission{}, err
	}
	return s.admitChildPreparedTx(ctx, nil, producer, prepared, nil, &parent)
}

// AdmitExecutableChildTx joins child admission and enrollment to a caller-owned writer.
// It never opens, commits, or rolls back a transaction.
func (s *Store) AdmitExecutableChildTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, input seam.ChildCreateCommand, parentBinding seam.WorkBindingIntent) (seam.ChildAdmission, error) {
	if s == nil || s.ledger == nil {
		return seam.ChildAdmission{}, admissionProtocol("store_unavailable", "The conversation store is unavailable.")
	}
	return s.admitChildTx(ctx, nil, producer, input, &parentBinding)
}

// AdmitExecutableSelectionChildTx admits any explicit child selection and joins its
// execution enrollment to either a legacy binding or a route/model parent target.
func (s *Store) AdmitExecutableSelectionChildTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, input seam.ChildCreateCommand, parentBinding *seam.WorkBindingIntent, parentRouteModel *seam.RouteModelCoordinate) (seam.ChildAdmission, error) {
	if (parentBinding == nil) == (parentRouteModel == nil) {
		return seam.ChildAdmission{}, admissionProtocol("parent_selection", "Exactly one parent result selection is required.")
	}
	if s == nil || s.ledger == nil {
		return seam.ChildAdmission{}, admissionProtocol("store_unavailable", "The conversation store is unavailable.")
	}
	prepared, err := prepareChildAdmission(input)
	if err != nil {
		return seam.ChildAdmission{}, err
	}
	return s.admitChildPreparedTx(ctx, nil, producer, prepared, parentBinding, parentRouteModel)
}
