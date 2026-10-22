package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

func (s *Store) admitChildTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, input seam.ChildCreateCommand, parentBinding *seam.WorkBindingIntent) (seam.ChildAdmission, error) {
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return seam.ChildAdmission{}, admissionProtocol("transaction_owner", "The child admission transaction does not belong to this store.")
	}
	prepared, err := prepareChildAdmission(input)
	if err != nil {
		return seam.ChildAdmission{}, err
	}
	return s.admitChildPreparedTx(ctx, tx, producer, prepared, parentBinding, nil)
}

func (s *Store) admitChildPreparedTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, prepared canonicalChildAdmission, parentBinding *seam.WorkBindingIntent, parentRouteModel *seam.RouteModelCoordinate) (out seam.ChildAdmission, err error) {
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return out, admissionProtocol("transaction_owner", "The child admission transaction does not belong to this store.")
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	cmd, acceptedJSON, digest := prepared.cmd, prepared.acceptedJSON, prepared.digest
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, admissionProtocol("identity_digest", "The producer identity could not be recorded.")
	}
	if cmd.RouteModel == nil && s.workBindingValidator == nil {
		return out, configAdmissionError("binding_validator_missing", "The work binding authority is not configured.")
	}
	if err = producer.lifetime.Err(); err != nil {
		return out, producerUnavailable("producer_capability_ended")
	}
	// Replay is deliberately before current resource/head/attachment checks.
	var previousDigest, previousResult, previousCommand string
	err = tx.QueryRow(ctx, `SELECT request_digest,result_json,accepted_command_json FROM work_origins WHERE producer_key=? AND command_id=?`, key, string(cmd.CommandID)).Scan(&previousDigest, &previousResult, &previousCommand)
	if err == nil {
		prior, replayErr := replayChildAdmission(previousCommand, previousResult, previousDigest, cmd, producer.identity)
		if replayErr != nil {
			return out, replayErr
		}
		out = *prior
		if parentBinding != nil {
			if _, err = s.enrollWorkExecutionTx(ctx, tx, producer, seam.WorkExecutionEnroll{WorkOriginID: out.WorkOriginID, ProducerRevision: cmd.ProducerRevision, ExpectedConfigRevision: cmd.ExpectedConfigRevision, ParentBinding: parentBinding}); err != nil {
				return out, err
			}
		}
		if parentRouteModel != nil {
			if _, err = s.enrollWorkExecutionTx(ctx, tx, producer, seam.WorkExecutionEnroll{WorkOriginID: out.WorkOriginID, ProducerRevision: cmd.ProducerRevision, ExpectedConfigRevision: cmd.ExpectedConfigRevision, ParentRouteModel: parentRouteModel}); err != nil {
				return out, err
			}
		}
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err = producer.validator(ctx, tx, producer.identity, cmd.ProducerRevision); err != nil {
		return out, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The producer resource is unavailable.")
	}
	if err = producer.lifetime.Err(); err != nil {
		return out, producerUnavailable("producer_capability_ended")
	}
	if err = validateProducerParent(ctx, tx, producer.identity, cmd); err != nil {
		return out, err
	}
	if err = validateStandingAgent(ctx, tx, cmd.ChildStandingAgentID); err != nil {
		return out, err
	}
	if err = validateParentOrigin(ctx, tx, cmd.ParentWorkOriginID, cmd.Destination); err != nil {
		return out, err
	}
	if cmd.OriginalAttachment != nil {
		attachment := cmd.OriginalAttachment
		if attachment.ConversationID != cmd.Source.ConversationID {
			return out, attachmentRefusal("attachment_parent_mismatch")
		}
		if _, err = validateAttachmentTx(ctx, tx, *attachment); err != nil {
			return out, err
		}
	}
	if err = s.validateWorkSelectionTx(ctx, tx, cmd.ExpectedConfigRevision, cmd.Binding, cmd.RouteModel); err != nil {
		return out, typedAdmissionError(err, seam.CodeConfigInvalid, seam.PhaseValidation, "selection_refused", "The requested work route and model are not available.")
	}
	if err = producer.lifetime.Err(); err != nil {
		return out, producerUnavailable("producer_capability_ended")
	}
	if prepared.agentErr != nil {
		return out, prepared.agentErr
	}
	if err = s.validateChildDefinition(ctx, tx, cmd.ExpectedConfigRevision, cmd.ChildStandingAgentID, prepared.agent); err != nil {
		return out, err
	}
	rootID, err := parentRootTx(ctx, tx, cmd.Source.ConversationID)
	if err != nil {
		return out, err
	}
	title := strings.TrimSpace(cmd.Title)
	source := "explicit"
	if title == "" {
		title = "New conversation"
		source = "pending"
	}
	child, err := createRootWithTitleSourceTx(ctx, tx, cmd.ChildStandingAgentID, title, source)
	if err != nil {
		return out, err
	}
	if source == "pending" {
		if _, err = setPendingInputTitleTx(ctx, tx, child.ConversationID, cmd.Input); err != nil {
			return out, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE conversation_metadata SET root_conversation_id=?,parent_conversation_id=?,branch_head_id=? WHERE conversation_id=?`, string(rootID), string(cmd.Source.ConversationID), string(cmd.Source.HeadID), string(child.ConversationID)); err != nil {
		return out, err
	}
	var childAttachment *seam.ConversationAttachment
	if cmd.OriginalAttachment != nil {
		a, openErr := openAttachmentTx(ctx, tx, cmd.OriginalAttachment.Endpoint, child.ConversationID)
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
	if err = bumpCatalogRevisionTx(ctx, tx); err != nil {
		return out, err
	}
	out.CatalogRevision, err = catalogRevisionTx(ctx, tx)
	if err != nil {
		return out, err
	}
	resultJSON, err := json.Marshal(out)
	if err != nil {
		return out, admissionProtocol("receipt_encoding", "The child admission receipt could not be encoded.")
	}
	if err = insertWorkOrigin(ctx, tx, key, producer.identity, cmd, acceptedJSON, digest, resultJSON, out); err != nil {
		return out, err
	}
	if parentBinding != nil {
		if _, err = s.enrollWorkExecutionTx(ctx, tx, producer, seam.WorkExecutionEnroll{WorkOriginID: out.WorkOriginID, ProducerRevision: cmd.ProducerRevision, ExpectedConfigRevision: cmd.ExpectedConfigRevision, ParentBinding: parentBinding}); err != nil {
			return out, err
		}
	}
	if parentRouteModel != nil {
		if _, err = s.enrollWorkExecutionTx(ctx, tx, producer, seam.WorkExecutionEnroll{WorkOriginID: out.WorkOriginID, ProducerRevision: cmd.ProducerRevision, ExpectedConfigRevision: cmd.ExpectedConfigRevision, ParentRouteModel: parentRouteModel}); err != nil {
			return out, err
		}
	}
	return out, nil
}

func (s *Store) AdmitExecutableSelectionPreparedChildTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, prepared PreparedChildAdmission, parentBinding *seam.WorkBindingIntent, parentRouteModel *seam.RouteModelCoordinate) (seam.ChildAdmission, error) {
	if (parentBinding == nil) == (parentRouteModel == nil) {
		return seam.ChildAdmission{}, admissionProtocol("parent_selection", "Exactly one parent result selection is required.")
	}
	return s.admitChildPreparedTx(ctx, tx, producer, prepared.inner, parentBinding, parentRouteModel)
}

// AdmitExecutableRouteModelChildTx is the binding-free counterpart used by
// DAG route/model choices. The parent-result target is preserved separately
// from the child route, since a child may execute through another account.
func (s *Store) AdmitExecutableRouteModelChildTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, input seam.ChildCreateCommand, parent seam.RouteModelCoordinate) (seam.ChildAdmission, error) {
	if input.RouteModel == nil || !validWorkRouteSelection(parent.RouteModelIntent) || !parent.ProvenanceValid() {
		return seam.ChildAdmission{}, admissionProtocol("route_model_parent", "Child dispatch and parent result choices must both be explicit.")
	}
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return seam.ChildAdmission{}, admissionProtocol("transaction_owner", "The child admission transaction does not belong to this store.")
	}
	prepared, err := prepareChildAdmission(input)
	if err != nil {
		return seam.ChildAdmission{}, err
	}
	return s.admitChildPreparedTx(ctx, tx, producer, prepared, nil, &parent)
}

// AdmitExecutableChildTx joins child admission and enrollment to a caller-owned writer.
// It never opens, commits, or rolls back a transaction.
func (s *Store) AdmitExecutableChildTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, input seam.ChildCreateCommand, parentBinding seam.WorkBindingIntent) (seam.ChildAdmission, error) {
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return seam.ChildAdmission{}, admissionProtocol("transaction_owner", "The child admission transaction does not belong to this store.")
	}
	return s.admitChildTx(ctx, tx, producer, input, &parentBinding)
}

// AdmitExecutableSelectionChildTx admits any explicit child selection and joins its
// execution enrollment to either a legacy binding or a route/model parent target.
func (s *Store) AdmitExecutableSelectionChildTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, input seam.ChildCreateCommand, parentBinding *seam.WorkBindingIntent, parentRouteModel *seam.RouteModelCoordinate) (seam.ChildAdmission, error) {
	if (parentBinding == nil) == (parentRouteModel == nil) {
		return seam.ChildAdmission{}, admissionProtocol("parent_selection", "Exactly one parent result selection is required.")
	}
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return seam.ChildAdmission{}, admissionProtocol("transaction_owner", "The child admission transaction does not belong to this store.")
	}
	prepared, err := prepareChildAdmission(input)
	if err != nil {
		return seam.ChildAdmission{}, err
	}
	return s.admitChildPreparedTx(ctx, tx, producer, prepared, parentBinding, parentRouteModel)
}
