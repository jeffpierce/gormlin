package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordWorkDecision keeps a refused or held work dispatch for this process so
// a retry of the same command sees the same decision.
func (w *WorkDispatch) RecordWorkDecision(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, outcome seam.Outcome) (decision *seam.WorkAdmissionDecision, prior *seam.Accepted, err error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	if err = w.valid(); err != nil {
		return nil, nil, err
	}
	if err = w.pendingWorkRequestError(); err != nil {
		return nil, nil, err
	}
	if saved, pendingErr := w.reconcilePendingDecision(ctx); pendingErr != nil || saved != nil {
		return nil, saved, pendingErr
	}
	claim := commandClaimFromContext(ctx)
	owned := claim == nil
	if owned {
		claim, err = reserveOwnedCommand(commandOwnerDecision, w.command.CommandID, workCommandReservationIdentity(w.command, w.producer.identity))
	} else {
		claim, err = requireWorkCommandClaim(ctx, w.command, w.producer.identity)
	}
	if err != nil {
		return nil, nil, err
	}
	completed := false
	if owned {
		defer func() { claim.finish(completed) }()
	}
	ctx = withCommandClaim(ctx, claim)
	defer func() {
		if err != nil {
			refusalLog(w.store.log, err, "conversation.work.decision_refused", "module", "conversation", "work_origin_id", w.command.WorkOriginID, "command_id", w.command.CommandID, "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		}
	}()
	if !claim.existing {
		origin, loadErr := w.loadOrigin(ctx)
		if loadErr != nil {
			return nil, nil, loadErr
		}
		if retained, replayErr := w.retainedWorkReplay(ctx, origin); replayErr != nil || retained != nil {
			return nil, retained, replayErr
		}
	}
	workAdmitMu.Lock()
	locked := true
	defer func() {
		if locked {
			workAdmitMu.Unlock()
		}
	}()
	if err = w.pendingWorkRequestError(); err != nil {
		return nil, nil, err
	}
	if saved, e := w.checkedDecision(ctx); e != nil || saved != nil {
		completed = e == nil && saved != nil
		if completed {
			claim.markCommitted()
		}
		return saved, nil, e
	}
	origin, err := w.loadOrigin(ctx)
	if err != nil {
		return nil, nil, err
	}
	if saved, e := w.replay(ctx); e != nil || saved != nil {
		completed = e == nil && saved != nil
		if completed {
			claim.markCommitted()
		}
		return nil, saved, e
	}
	if claim.existing {
		return nil, nil, admissionConflict("work_decision_command_conflict", "This command already belongs to a different work action.")
	}
	if origin.kind == "child" {
		stop, stopErr := readChildStop(ctx, w.producer, w.command.WorkOriginID)
		if stopErr != nil {
			return nil, nil, stopErr
		}
		if stop != nil {
			return nil, nil, childStopRefusal()
		}
	}
	if err = w.producer.validator(ctx, w.producer.identity, w.command.ProducerRevision); err != nil {
		return nil, nil, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The work producer resource is unavailable.")
	}
	_, err = readCoordinate(ctx, w.command.Target.ConversationID)
	if err != nil {
		return nil, nil, err
	}
	d := seam.WorkAdmissionDecision{SchemaVersion: seam.WorkAdmissionDecisionSchema, DecisionID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), WorkOriginID: w.command.WorkOriginID, Command: w.command, Observation: accepted, Outcome: outcome, CreatedAt: time.Now().UTC()}
	if err = w.valid(); err != nil {
		return nil, nil, err
	}
	if accepted.OperationID == "" {
		return nil, nil, admissionProtocol("work_decision_operation", "The original decision operation is unavailable.")
	}
	work.mu.Lock()
	if len(work.pendingDecisions) >= maxPendingWorkDecisions || work.pendingDecisions[d.Command.CommandID] != nil {
		work.mu.Unlock()
		return nil, nil, journalError(seam.CodeRouteUnavailable, "work_decision_capacity", "Work decisions are still being saved. Try again later.")
	}
	work.mu.Unlock()
	if err = claim.markPossibleEffectFor(accepted.OperationID); err != nil {
		return nil, nil, err
	}
	pending := &pendingWorkDecision{producer: w.producer.identity, decision: d, claimKind: claim.kind, active: true}
	work.mu.Lock()
	work.pendingDecisions[d.Command.CommandID] = pending
	work.mu.Unlock()
	defer func() {
		work.mu.Lock()
		if work.pendingDecisions[d.Command.CommandID] == pending {
			pending.active = false
		}
		work.mu.Unlock()
	}()
	workAdmitMu.Unlock()
	locked = false
	if err = w.persistWorkDecision(ctx, w.producer.identity, d); err != nil {
		return nil, nil, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "work_decision_pending", "The original work decision could not be saved.")
	}
	work.mu.Lock()
	if work.pendingDecisions[d.Command.CommandID] != pending {
		work.mu.Unlock()
		return nil, nil, journalError(seam.CodeRouteUnavailable, "work_decision_owner_changed", "The original work decision owner changed.")
	}
	work.decisions[workDecisionKey{d.WorkOriginID, d.Command.CommandID}] = d
	work.decided[d.Command.CommandID] = d.WorkOriginID
	delete(work.pendingDecisions, d.Command.CommandID)
	work.mu.Unlock()
	signalWork(WorkChangeDecision)
	completed = true
	claim.markCommitted()
	code := "held"
	if accepted.Error != nil {
		code = string(accepted.Error.Code)
	}
	w.store.log.Info("conversation.work.decision_recorded", "module", "conversation", "work_origin_id", d.WorkOriginID, "command_id", d.Command.CommandID, "decision_id", d.DecisionID, "receipt_id", d.ReceiptID, "operation_id", accepted.OperationID, "conversation_id", accepted.ConversationID, "generation", accepted.ExpectedConversationGeneration, "outcome", d.Outcome, "code", code)
	return &d, nil, nil
}
