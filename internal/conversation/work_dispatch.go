package conversation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// WorkDispatch is immutable after construction. Returned commands do not share
// maps or input with the capability's authority.
type WorkDispatch struct {
	store        *Store
	producer     *WorkProducer
	owner        seam.SurfaceEndpoint
	command      seam.WorkDispatchCommand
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
	return &WorkDispatch{store: s, producer: producer, owner: owner, command: frozen, invocationID: seam.NewOpaqueID(), messageID: seam.NewOpaqueID()}, nil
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
	if err := w.producer.validFor(w.store); err != nil {
		return err
	}
	_, err := loadOriginForIdentity(context.Background(), w.producer.identity, w.command.WorkOriginID)
	return err
}
func (w *WorkDispatch) Prepare(ctx context.Context) (seam.SendCommand, *seam.Accepted, error) {
	if err := w.valid(); err != nil {
		return seam.SendCommand{}, nil, err
	}
	if prior, pendingErr := w.reconcilePendingDecision(ctx); pendingErr != nil || prior != nil {
		return seam.SendCommand{}, prior, pendingErr
	}
	if decision, replayErr := w.replayDecision(ctx); replayErr != nil || decision != nil {
		return seam.SendCommand{}, decision, replayErr
	}
	origin, err := w.loadOrigin(ctx)
	if err != nil {
		return seam.SendCommand{}, nil, err
	}
	if origin.kind != "child" {
		return seam.SendCommand{}, nil, admissionProtocol("wake_uses_inbox", "Wake input is delivered by the conversation inbox.")
	}
	prior, err := w.replay(ctx)
	if err != nil || prior != nil {
		return seam.SendCommand{}, prior, err
	}
	prior, err = w.prepareRetainedWork(ctx, origin)
	if err != nil || prior != nil {
		return seam.SendCommand{}, prior, err
	}
	if w.command.Sequence > 1 {
		if err = validateWorkContinuationScope(ctx, w.command); err != nil {
			return seam.SendCommand{}, nil, err
		}
	}
	if origin.kind == "child" {
		stop, stopErr := readChildStop(ctx, w.producer, w.command.WorkOriginID)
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
		OperatorGrant: origin.operatorGrant.Clone(), CommandID: w.command.CommandID, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID,
		ConversationHeadID: target.HeadID, ExpectedConversationGeneration: target.Generation, MessageID: w.messageID, MessageGeneration: seam.FirstMessageGeneration,
		ModelBindingID: origin.binding.ModelBindingID, ExecutionMode: workSelectionMode(origin), RouteModel: workRouteIntent(origin.routeModel), Input: input, InboxItems: inboxIDs, InboxBatch: inboxBatch, Stream: w.command.Stream, ClientCapabilities: capabilities,
		Origin: &seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: w.owner, ConversationID: target.ConversationID},
			Work: &seam.AcceptedWorkOrigin{WorkOriginID: w.command.WorkOriginID, OriginOperationID: origin.operationID, InvocationID: w.invocationID, OriginKind: origin.kind, Producer: w.producer.identity}}}, nil
}
func (w *WorkDispatch) beginWorkDispatch(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, requestStop func(context.Context, seam.WorkStopCause) (seam.CancelOutcome, error), retainedOwner bool) (out *seam.Accepted, err error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	if err = w.valid(); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			refusalLog(w.store.log, err, "conversation.work.dispatch_refused", "module", "conversation", "work_origin_id", w.command.WorkOriginID, "command_id", w.command.CommandID, "cause_type", admissionErrorCause(err), "code", admissionErrorCode(err))
		}
	}()
	if prior, pendingErr := w.reconcilePendingDecision(ctx); pendingErr != nil || prior != nil {
		return prior, pendingErr
	}
	claim := commandClaimFromContext(ctx)
	owned := claim == nil
	if owned {
		claim, err = reserveOwnedCommand(commandOwnerDispatch, w.command.CommandID, workCommandReservationIdentity(w.command, w.producer.identity))
	} else {
		claim, err = requireWorkCommandClaim(ctx, w.command, w.producer.identity)
	}
	if err != nil {
		return nil, err
	}
	completed := false
	if owned {
		defer func() { claim.Finish(completed) }()
	}
	ctx = withCommandClaim(ctx, claim)
	if !claim.existing {
		if err = w.pendingWorkRequestError(); err != nil {
			return nil, err
		}
		origin, loadErr := w.loadOrigin(ctx)
		if loadErr != nil {
			return nil, loadErr
		}
		if origin.kind != "child" {
			return nil, admissionProtocol("wake_uses_inbox", "Wake input is delivered by the conversation inbox.")
		}
		if retained, replayErr := w.retainedWorkReplay(ctx, origin); replayErr != nil || retained != nil {
			return retained, replayErr
		}
	}
	workAdmitMu.Lock()
	locked := true
	admissionEntered := false
	defer func() {
		panicValue := recover()
		if locked {
			workAdmitMu.Unlock()
		}
		// A failure after the admission entered the boundary is settled here, in
		// process: the boundary is freed and the intent closed, and the caller
		// gets the ordinary cause, not a held admission to reconcile.
		settlePending := func(cause any) {
			if !admissionEntered {
				return
			}
			deliverPendingWorkStop(ctx, w.command.WorkOriginID)
			w.store.settleFailedWorkAdmission(ctx, w.command.WorkOriginID, accepted.OperationID, cause)
		}
		if panicValue != nil {
			func() {
				defer func() { _ = recover() }()
				settlePending(panicValue)
			}()
			panic(panicValue)
		}
		if err != nil {
			settlePending(err)
			var unsettled *seam.WorkAdmissionUnsettledError
			if admissionEntered && errors.As(err, &unsettled) && unsettled.Cause != nil {
				err = unsettled.Cause
			}
		}
	}()
	if decision, replayErr := w.replayDecision(ctx); replayErr != nil || decision != nil {
		return decision, replayErr
	}
	origin, err := w.loadOrigin(ctx)
	if err != nil {
		return nil, err
	}
	if origin.kind != "child" {
		return nil, admissionProtocol("wake_uses_inbox", "Wake input is delivered by the conversation inbox.")
	}
	if prior, e := w.replay(ctx); e != nil || prior != nil {
		return prior, e
	}
	if claim.existing {
		return nil, admissionConflict("work_command_owned", "This work command was already sent; it was not sent again.")
	}
	stop, stopErr := readChildStop(ctx, w.producer, w.command.WorkOriginID)
	if stopErr != nil {
		return nil, stopErr
	}
	if stop != nil {
		return nil, childStopRefusal()
	}
	if err = w.producer.validator(ctx, w.producer.identity, w.command.ProducerRevision); err != nil {
		return nil, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The work producer resource is unavailable.")
	}
	if err = w.store.validateWorkDispatchSelection(ctx, w.command.ExpectedConfigRevision, origin.binding, origin.routeModel, accepted); err != nil {
		return nil, err
	}
	if w.command.Sequence > 1 {
		if err = w.store.validateWorkContinuation(ctx, w.command, origin.operationID); err != nil {
			if errors.Is(err, errInboxLifecycleChanged) {
				return nil, journalError(seam.CodeGenerationStale, "inbox_batch_changed", "Pending inputs changed; the host will gather the complete batch.")
			}
			return nil, err
		}
	}
	sequence := uint64(1)
	if w.command.Sequence > 1 {
		sequence = w.command.Sequence
	}
	commandJSON, e := json.Marshal(w.command)
	if e != nil {
		return nil, e
	}
	frozenSend, sendJSON, e := freezeWorkSend(cmd)
	if e != nil {
		return nil, e
	}
	frozenAccepted, acceptedJSON, e := freezeWorkAccepted(accepted)
	if e != nil {
		return nil, e
	}
	originJSON, e := json.Marshal(cmd.Origin)
	if e != nil {
		return nil, e
	}
	entry := workInvocationStored{Invocation: seam.WorkInvocation{InvocationID: w.invocationID, WorkOriginID: w.command.WorkOriginID, Sequence: sequence,
		Command: w.command, Accepted: frozenAccepted, CreatedAt: accepted.CreatedAt.UTC()},
		CommandJSON: string(commandJSON), AcceptedJSON: acceptedJSON, OriginJSON: string(originJSON), OperationID: string(accepted.OperationID)}
	if w.command.Sequence > 1 {
		if len(cmd.InboxItems) != 0 {
			if err = claim.markPossibleEffectFor(accepted.OperationID); err != nil {
				return nil, err
			}
		}
		if err = w.store.claimInboxStart(ctx, cmd, accepted.OperationID); err != nil {
			if errors.Is(err, errInboxLifecycleChanged) {
				return nil, journalError(seam.CodeGenerationStale, "inbox_batch_changed", "Pending inputs changed; the host will gather the complete batch.")
			}
			return nil, err
		}
	}
	if err = w.store.persistDispatchAdmission(ctx, cmd, accepted, false, &admissionEntered, func() error {
		return w.admitAtWorkBoundary(ctx, frozenSend, frozenAccepted, entry, sendJSON, acceptedJSON, requestStop, retainedOwner)
	}, &w.command); err != nil {
		if claimErr := w.store.settleInboxClaimAdmission(ctx, cmd.InboxItems, accepted.OperationID, admissionEntered); claimErr != nil {
			err = errors.Join(claimErr, err)
		}
		if admissionEntered {
			return nil, unsettledWorkAdmission(accepted.OperationID, err)
		}
		return nil, err
	}
	if err = w.store.settleInboxClaimAdmission(ctx, cmd.InboxItems, accepted.OperationID, true); err != nil {
		return nil, unsettledWorkAdmission(accepted.OperationID, err)
	}
	workAdmitMu.Unlock()
	locked = false
	if err = finishWorkAdmission(ctx, w.command.WorkOriginID, entry); err != nil {
		return nil, err
	}
	completed = true
	w.store.log.Info("conversation.work.dispatched", "module", "conversation", "work_origin_id", w.command.WorkOriginID, "invocation_id", w.invocationID, "operation_id", accepted.OperationID, "origin_operation_id", origin.operationID, "conversation_id", cmd.ConversationID, "generation", cmd.ExpectedConversationGeneration, "config_revision", w.command.ExpectedConfigRevision, "outcome", "admitted")
	return nil, nil
}
