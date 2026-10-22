package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"reflect"
	"time"
)

const workDispatchAction = "work-dispatch"

// WorkDispatch is immutable after construction. Returned commands do not share
// maps or input with the capability's authority.
type WorkDispatch struct {
	store        *Store
	producer     *WorkProducer
	owner        seam.SurfaceEndpoint
	command      seam.WorkDispatchCommand
	digest       string
	invocationID seam.OpaqueID
	messageID    seam.OpaqueID
}

var _ seam.WorkDispatchAdmission = (*WorkDispatch)(nil)

func (s *Store) NewWorkDispatch(producer *WorkProducer, owner seam.SurfaceEndpoint, command seam.WorkDispatchCommand) (*WorkDispatch, error) {
	if err := producer.validFor(s); err != nil {
		return nil, err
	}
	for _, id := range []seam.OpaqueID{command.CommandID, command.WorkOriginID, command.Target.ConversationID, command.Target.StandingAgentID, command.Target.HeadID} {
		if !boundedIdentity(string(id), 512) {
			return nil, admissionProtocol("command_identity", "The work dispatch identity is invalid.")
		}
	}
	if command.ProducerRevision <= 0 || command.ExpectedConfigRevision == 0 || command.ExpectedConfigRevision > uint64(^uint64(0)>>1) || command.Target.Generation < 0 {
		return nil, admissionProtocol("command_shape", "The work dispatch coordinates are invalid.")
	}
	body, err := json.Marshal(command)
	if err != nil || len(body) > seam.MaxWorkCommandBytes {
		return nil, admissionProtocol("command_bounds", "The work dispatch command exceeds its bound.")
	}
	var frozen seam.WorkDispatchCommand
	if err = json.Unmarshal(body, &frozen); err != nil {
		return nil, err
	}
	digest, err := workDispatchDigest(frozen)
	if err != nil {
		return nil, err
	}
	return &WorkDispatch{store: s, producer: producer, owner: owner, command: frozen, digest: digest, invocationID: seam.NewOpaqueID(), messageID: seam.NewOpaqueID()}, nil
}
func workDispatchDigest(cmd seam.WorkDispatchCommand) (string, error) {
	body, err := json.Marshal(struct {
		Action  string                   `json:"action"`
		Command seam.WorkDispatchCommand `json:"command"`
	}{workDispatchAction, cmd})
	if err != nil || len(body) > seam.MaxWorkCommandBytes {
		return "", admissionProtocol("command_bounds", "The work dispatch command exceeds its bound.")
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}
func (w *WorkDispatch) MatchesStores(message seam.MessageStore, journal seam.DispatchJournal) bool {
	if w == nil || w.store == nil {
		return false
	}
	m, mok := message.(*Store)
	j, jok := journal.(*Store)
	return mok && jok && m == w.store && j == w.store
}
func (w *WorkDispatch) valid() error {
	if w == nil || w.store == nil {
		return producerUnavailable("dispatch_capability_invalid")
	}
	return w.producer.validFor(w.store)
}
func (w *WorkDispatch) Prepare(ctx context.Context) (seam.SendCommand, *seam.Accepted, error) {
	if err := w.valid(); err != nil {
		return seam.SendCommand{}, nil, err
	}
	tx, err := w.store.ledger.BeginRead(ctx)
	if err != nil {
		return seam.SendCommand{}, nil, err
	}
	defer tx.Close()
	if err = w.valid(); err != nil {
		return seam.SendCommand{}, nil, err
	}
	if decision, replayErr := w.replayDecision(ctx, tx); replayErr != nil || decision != nil {
		return seam.SendCommand{}, decision, replayErr
	}
	origin, err := w.loadOrigin(ctx, tx)
	if err != nil {
		return seam.SendCommand{}, nil, err
	}
	if w.command.Sequence > 1 {
		if err = validateWorkContinuationScope(ctx, tx, w.command); err != nil {
			return seam.SendCommand{}, nil, err
		}
	}
	if origin.kind != "child" {
		return seam.SendCommand{}, nil, admissionProtocol("wake_uses_inbox", "Wake input is delivered by the conversation inbox.")
	}
	prior, err := w.replay(ctx, tx)
	if err != nil || prior != nil {
		return seam.SendCommand{}, prior, err
	}
	if origin.kind == "child" {
		stop, stopErr := readChildStopTx(ctx, tx, w.producer, w.command.WorkOriginID)
		if stopErr != nil {
			return seam.SendCommand{}, nil, stopErr
		}
		if stop != nil {
			return seam.SendCommand{}, nil, childStopRefusal()
		}
	}
	cmd, err := w.prepared(origin)
	return cmd, nil, err
}
func (w *WorkDispatch) prepared(origin dispatchOrigin) (seam.SendCommand, error) {
	if origin.target.StandingAgentID != w.command.Target.StandingAgentID || (w.command.Sequence <= 1 && origin.target.ConversationID != w.command.Target.ConversationID) {
		return seam.SendCommand{}, admissionConflict("work_target_identity", "The dispatch target differs from its saved work destination.")
	}
	raw, _ := json.Marshal(w.command.ClientCapabilities)
	var capabilities seam.ClientCapabilities
	if err := json.Unmarshal(raw, &capabilities); err != nil {
		return seam.SendCommand{}, err
	}
	target := w.command.Target
	input := origin.input
	var inboxIDs []seam.OpaqueID
	var inboxBatch []seam.InboxItem
	if w.command.Sequence > 1 {
		input = seam.InboxContent(w.command.InboxBatch)
		inboxIDs = append([]seam.OpaqueID(nil), w.command.InboxItems...)
		inboxBatch = append([]seam.InboxItem(nil), w.command.InboxBatch...)
	}
	return seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand, ConfigRevision: seam.ConfigRevisionInt(int64(w.command.ExpectedConfigRevision))},
		CommandID: w.command.CommandID, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID,
		ConversationHeadID: target.HeadID, ExpectedConversationGeneration: target.Generation, MessageID: w.messageID, MessageGeneration: seam.FirstMessageGeneration,
		ModelBindingID: origin.binding.ModelBindingID, ExecutionMode: workSelectionMode(origin), RouteModel: workRouteIntent(origin.routeModel), Input: input, InboxItems: inboxIDs, InboxBatch: inboxBatch, Stream: w.command.Stream, ClientCapabilities: capabilities,
		Origin: &seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: w.owner, ConversationID: target.ConversationID},
			Work: &seam.AcceptedWorkOrigin{WorkOriginID: w.command.WorkOriginID, OriginOperationID: origin.operationID, InvocationID: w.invocationID, OriginKind: origin.kind, Producer: w.producer.identity}}}, nil
}
func (w *WorkDispatch) BeginWorkDispatch(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) (out *seam.Accepted, err error) {
	if err = w.valid(); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			w.store.log.Warn("conversation.work.dispatch_refused", "module", "conversation", "work_origin_id", w.command.WorkOriginID, "command_id", w.command.CommandID, "cause_type", admissionErrorCause(err), "code", admissionErrorCode(err))
		}
	}()
	tx, err := w.store.ledger.BeginWrite(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = w.valid(); err != nil {
		return nil, err
	}
	if decision, replayErr := w.replayDecision(ctx, tx); replayErr != nil || decision != nil {
		return decision, replayErr
	}
	origin, err := w.loadOrigin(ctx, tx)
	if err != nil {
		return nil, err
	}
	if origin.kind != "child" {
		return nil, admissionProtocol("wake_uses_inbox", "Wake input is delivered by the conversation inbox.")
	}
	if prior, e := w.replay(ctx, tx); e != nil || prior != nil {
		return prior, e
	}
	if origin.kind == "child" {
		stop, stopErr := readChildStopTx(ctx, tx, w.producer, w.command.WorkOriginID)
		if stopErr != nil {
			return nil, stopErr
		}
		if stop != nil {
			return nil, childStopRefusal()
		}
	}
	expected, err := w.prepared(origin)
	if err != nil {
		return nil, err
	}
	if err = validatePreparedWork(cmd, expected, accepted); err != nil {
		return nil, err
	}
	if err = decisionCommandCollision(ctx, tx, w.command.CommandID, w.command.WorkOriginID); err != nil {
		return nil, err
	}
	if err = w.producer.validator(ctx, tx, w.producer.identity, w.command.ProducerRevision); err != nil {
		return nil, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The work producer resource is unavailable.")
	}
	var principal seam.OpaqueID
	if err = tx.QueryRow(ctx, "SELECT principal_id FROM conversation_principals WHERE singleton=1").Scan(&principal); err != nil {
		return nil, err
	}
	if principal != w.producer.identity.PrincipalID || w.owner.PrincipalID != principal {
		return nil, producerUnavailable("principal_mismatch")
	}
	if err = requireEndpointTx(ctx, tx, w.owner); err != nil {
		return nil, err
	}
	if _, known, e := endpointProcessTx(ctx, tx, w.owner); e != nil {
		return nil, e
	} else if !known {
		return nil, orphanHeld("process_identity_missing", "Work dispatch requires a registered host process.")
	}
	if err = w.store.validateWorkDispatchSelectionTx(ctx, tx, w.command.ExpectedConfigRevision, origin.binding, origin.routeModel, accepted); err != nil {
		return nil, err
	}
	if w.command.Sequence > 1 {
		if err = w.store.validateWorkContinuationTx(ctx, tx, w.command, origin.operationID); err != nil {
			if errors.Is(err, errInboxLifecycleChanged) {
				if commitErr := tx.Commit(); commitErr != nil {
					return nil, commitErr
				}
				return nil, journalError(seam.CodeGenerationStale, "inbox_batch_changed", "Pending inputs changed; the host will gather the complete batch.")
			}
			return nil, err
		}
		if err = w.store.claimInboxStartTx(ctx, tx, cmd, accepted.OperationID); err != nil {
			if errors.Is(err, errInboxLifecycleChanged) {
				if commitErr := tx.Commit(); commitErr != nil {
					return nil, commitErr
				}
				return nil, journalError(seam.CodeGenerationStale, "inbox_batch_changed", "Pending inputs changed; the host will gather the complete batch.")
			}
			return nil, err
		}
	}
	if err = w.store.persistDispatchAdmissionTx(ctx, tx, cmd, accepted, false); err != nil {
		return nil, err
	}
	requestJSON, e := json.Marshal(w.command)
	if e != nil {
		return nil, e
	}
	if w.command.Sequence > 1 {
		_, err = tx.Exec(ctx, "INSERT INTO work_continuation_invocations(invocation_id,work_origin_id,sequence,command_id,request_digest,request_json,operation_id,previous_operation_id,rollover_command_id,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)",
			w.invocationID, w.command.WorkOriginID, w.command.Sequence, w.command.CommandID, w.digest, string(requestJSON), accepted.OperationID, w.command.PreviousOperationID, w.command.RolloverCommandID, accepted.CreatedAt.UTC().Format(time.RFC3339Nano))
	} else {
		_, err = tx.Exec(ctx, "INSERT INTO work_invocations(invocation_id,work_origin_id,command_id,request_digest,request_json,operation_id,created_at) VALUES(?,?,?,?,?,?,?)", w.invocationID, w.command.WorkOriginID, w.command.CommandID, w.digest, string(requestJSON), accepted.OperationID, accepted.CreatedAt.UTC().Format(time.RFC3339Nano))
	}
	if err != nil {
		return nil, err
	}

	if err = tx.Commit(); err != nil {
		return nil, err
	}
	w.store.log.Info("conversation.work.dispatched", "module", "conversation", "work_origin_id", w.command.WorkOriginID, "invocation_id", w.invocationID, "operation_id", accepted.OperationID, "origin_operation_id", origin.operationID, "conversation_id", cmd.ConversationID, "generation", cmd.ExpectedConversationGeneration, "config_revision", w.command.ExpectedConfigRevision, "outcome", "admitted")
	return nil, nil
}
func validatePreparedWork(cmd, expected seam.SendCommand, accepted seam.Accepted) error {
	cmdEnvelope := cmd.Envelope
	cmd.Envelope = seam.Envelope{}
	expected.Envelope = seam.Envelope{}
	// The prepared target's head is an observation. MessageAuthority resolves
	// the current head; persistDispatchAdmissionTx validates it in this write.
	expected.ConversationHeadID, expected.ExpectedConversationGeneration = cmd.ConversationHeadID, cmd.ExpectedConversationGeneration
	if !reflect.DeepEqual(cmd, expected) {
		return admissionConflict("dispatch_payload_mismatch", "The prepared work dispatch was changed.")
	}
	if accepted.SchemaVersion != seam.SchemaAccepted || accepted.OperationID == "" || accepted.TraceID == "" || accepted.ReceiptID == "" || accepted.CreatedAt.IsZero() ||
		accepted.CommandID != cmd.CommandID || accepted.ConversationID != cmd.ConversationID || accepted.StandingAgentID != cmd.StandingAgentID || accepted.ConversationHeadID != cmd.ConversationHeadID ||
		accepted.ExpectedConversationGeneration != cmd.ExpectedConversationGeneration || accepted.MessageID != cmd.MessageID || accepted.MessageGeneration != cmd.MessageGeneration ||
		accepted.Causal.ParentOperationID == nil || *accepted.Causal.ParentOperationID != cmd.Origin.Work.OriginOperationID || accepted.Causal.CommandID != cmd.CommandID ||
		accepted.Causal.ConversationID != cmd.ConversationID || accepted.Causal.MessageID != cmd.MessageID || accepted.Causal.CausalID == "" || accepted.Input == nil || !reflect.DeepEqual(*accepted.Input, cmd.Input) ||
		cmdEnvelope.OperationID != accepted.OperationID || cmdEnvelope.TraceID != accepted.TraceID {
		return admissionProtocol("acceptance_coordinate_mismatch", "The work acceptance does not match its prepared command.")
	}
	return nil
}
