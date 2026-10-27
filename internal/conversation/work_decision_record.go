package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordWorkDecision keeps a refused or held work dispatch for this process so
// a retry of the same command sees the same decision.
func (w *WorkDispatch) RecordWorkDecision(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, outcome seam.Outcome) (decision *seam.WorkAdmissionDecision, prior *seam.Accepted, err error) {
	if err = w.valid(); err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			w.store.log.Warn("conversation.work.decision_refused", "module", "conversation", "work_origin_id", w.command.WorkOriginID, "command_id", w.command.CommandID, "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		}
	}()
	workAdmitMu.Lock()
	defer workAdmitMu.Unlock()
	if saved, e := w.checkedDecision(ctx, nil); e != nil || saved != nil {
		return saved, nil, e
	}
	origin, err := w.loadOrigin(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	if saved, e := w.replay(ctx, nil); e != nil || saved != nil {
		return nil, saved, e
	}
	if origin.kind == "child" {
		stop, stopErr := readChildStopTx(ctx, nil, w.producer, w.command.WorkOriginID)
		if stopErr != nil {
			return nil, nil, stopErr
		}
		if stop != nil {
			return nil, nil, childStopRefusal()
		}
	}
	if err = decisionCommandCollision(ctx, nil, w.command.CommandID, w.command.WorkOriginID); err != nil {
		return nil, nil, err
	}
	expected, err := w.prepared(origin)
	if err != nil {
		return nil, nil, err
	}
	if err = validateDecisionCommand(cmd, expected, accepted, outcome, w.command); err != nil {
		return nil, nil, err
	}
	if err = w.producer.validator(ctx, nil, w.producer.identity, w.command.ProducerRevision); err != nil {
		return nil, nil, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The work producer resource is unavailable.")
	}
	principal, err := joinPrincipalID(ctx)
	if err != nil {
		return nil, nil, err
	}
	if principal != w.producer.identity.PrincipalID || w.owner.PrincipalID != principal {
		return nil, nil, producerUnavailable("principal_mismatch")
	}
	current, err := coordinateTx(ctx, nil, w.command.Target.ConversationID)
	if err != nil {
		return nil, nil, err
	}
	if current.StandingAgentID != w.command.Target.StandingAgentID {
		return nil, nil, admissionConflict("work_target_identity", "The work target standing identity changed.")
	}
	if err = requireEndpointTx(ctx, nil, w.owner); err != nil {
		return nil, nil, err
	}
	if _, known, e := endpointProcessTx(ctx, nil, w.owner); e != nil {
		return nil, nil, e
	} else if !known {
		return nil, nil, orphanHeld("process_identity_missing", "Work decisions require a registered host process.")
	}
	d := seam.WorkAdmissionDecision{SchemaVersion: seam.WorkAdmissionDecisionSchema, DecisionID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), WorkOriginID: w.command.WorkOriginID, Command: w.command, RequestDigest: w.digest, Observation: accepted, Outcome: outcome, CreatedAt: time.Now().UTC()}
	if err = w.valid(); err != nil {
		return nil, nil, err
	}
	work.mu.Lock()
	work.decisions[workDecisionKey{d.WorkOriginID, d.Command.CommandID}] = d
	work.decided[d.Command.CommandID] = d.WorkOriginID
	work.mu.Unlock()
	code := "held"
	if accepted.Error != nil {
		code = string(accepted.Error.Code)
	}
	w.store.log.Info("conversation.work.decision_recorded", "module", "conversation", "work_origin_id", d.WorkOriginID, "command_id", d.Command.CommandID, "decision_id", d.DecisionID, "receipt_id", d.ReceiptID, "operation_id", accepted.OperationID, "conversation_id", accepted.ConversationID, "generation", accepted.ExpectedConversationGeneration, "outcome", d.Outcome, "code", code)
	return &d, nil, nil
}
