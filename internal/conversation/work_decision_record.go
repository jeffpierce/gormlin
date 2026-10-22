package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *WorkDispatch) RecordWorkDecision(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, outcome seam.Outcome) (decision *seam.WorkAdmissionDecision, prior *seam.Accepted, err error) {
	if err = w.valid(); err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			w.store.log.Warn("conversation.work.decision_refused", "module", "conversation", "work_origin_id", w.command.WorkOriginID, "command_id", w.command.CommandID, "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		}
	}()
	tx, err := w.store.ledger.BeginWrite(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	if err = w.valid(); err != nil {
		return nil, nil, err
	}
	if saved, e := w.checkedDecision(ctx, tx); e != nil || saved != nil {
		return saved, nil, e
	}
	origin, err := w.loadOrigin(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	if saved, e := w.replay(ctx, tx); e != nil || saved != nil {
		return nil, saved, e
	}
	if origin.kind == "child" {
		stop, stopErr := readChildStopTx(ctx, tx, w.producer, w.command.WorkOriginID)
		if stopErr != nil {
			return nil, nil, stopErr
		}
		if stop != nil {
			return nil, nil, childStopRefusal()
		}
	}
	if err = decisionCommandCollision(ctx, tx, w.command.CommandID, w.command.WorkOriginID); err != nil {
		return nil, nil, err
	}
	expected, err := w.prepared(origin)
	if err != nil {
		return nil, nil, err
	}
	if err = validateDecisionCommand(cmd, expected, accepted, outcome, w.command); err != nil {
		return nil, nil, err
	}
	if err = w.producer.validator(ctx, tx, w.producer.identity, w.command.ProducerRevision); err != nil {
		return nil, nil, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The work producer resource is unavailable.")
	}
	var principal seam.OpaqueID
	if err = tx.QueryRow(ctx, "SELECT principal_id FROM conversation_principals WHERE singleton=1").Scan(&principal); err != nil {
		return nil, nil, err
	}
	if principal != w.producer.identity.PrincipalID || w.owner.PrincipalID != principal {
		return nil, nil, producerUnavailable("principal_mismatch")
	}
	current, err := coordinateTx(ctx, tx, w.command.Target.ConversationID)
	if err != nil {
		return nil, nil, err
	}
	if current.StandingAgentID != w.command.Target.StandingAgentID {
		return nil, nil, admissionConflict("work_target_identity", "The work target standing identity changed.")
	}
	if err = requireEndpointTx(ctx, tx, w.owner); err != nil {
		return nil, nil, err
	}
	if _, known, e := endpointProcessTx(ctx, tx, w.owner); e != nil {
		return nil, nil, e
	} else if !known {
		return nil, nil, orphanHeld("process_identity_missing", "Work decisions require a registered host process.")
	}
	requestJSON, err := json.Marshal(decisionRequest{Action: workDispatchAction, Command: w.command})
	if err != nil {
		return nil, nil, err
	}
	observationJSON, err := json.Marshal(accepted)
	if err != nil {
		return nil, nil, err
	}
	if len(requestJSON) > maxJournalPayload || len(observationJSON) > maxJournalPayload || len(requestJSON)+len(observationJSON) > 16<<20 {
		return nil, nil, admissionProtocol("decision_bounds", "The work decision exceeds its durable size limit.")
	}
	d := seam.WorkAdmissionDecision{SchemaVersion: seam.WorkAdmissionDecisionSchema, DecisionID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), WorkOriginID: w.command.WorkOriginID, Command: w.command, RequestDigest: w.digest, Observation: accepted, Outcome: outcome, CreatedAt: time.Now().UTC()}
	if err = w.valid(); err != nil {
		return nil, nil, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO work_dispatch_decisions(decision_id,receipt_id,work_origin_id,command_id,request_digest,request_json,observation_json,outcome,created_at) VALUES(?,?,?,?,?,?,?,?,?)`, d.DecisionID, d.ReceiptID, d.WorkOriginID, d.Command.CommandID, d.RequestDigest, string(requestJSON), string(observationJSON), d.Outcome, d.CreatedAt.Format(time.RFC3339Nano)); err != nil {
		return nil, nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, nil, err
	}
	code := "held"
	if accepted.Error != nil {
		code = string(accepted.Error.Code)
	}
	w.store.log.Info("conversation.work.decision_recorded", "module", "conversation", "work_origin_id", d.WorkOriginID, "command_id", d.Command.CommandID, "decision_id", d.DecisionID, "receipt_id", d.ReceiptID, "operation_id", accepted.OperationID, "conversation_id", accepted.ConversationID, "generation", accepted.ExpectedConversationGeneration, "outcome", d.Outcome, "code", code)
	return &d, nil, nil
}
