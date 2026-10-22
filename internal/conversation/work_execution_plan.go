package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func (s *Store) PrepareWorkExecutionPlan(ctx context.Context, p *WorkProducer, r seam.WorkExecutionPlanRequest) (seam.WorkDispatchCommand, error) {
	var zero seam.WorkDispatchCommand
	if err := p.validFor(s); err != nil {
		return zero, err
	}
	for _, id := range []seam.OpaqueID{r.WorkOriginID, r.Target.ConversationID, r.Target.StandingAgentID, r.Target.HeadID} {
		if !boundedIdentity(string(id), 512) {
			return zero, admissionProtocol("execution_plan_shape", "The requested plan coordinate is invalid.")
		}
	}
	if r.ProducerRevision <= 0 || r.ExpectedConfigRevision == 0 || r.ExpectedConfigRevision > uint64(^uint64(0)>>1) || r.Target.Generation < 0 || (r.PreviousCommandID != "" && !boundedIdentity(string(r.PreviousCommandID), 512)) {
		return zero, admissionProtocol("execution_plan_shape", "The requested plan coordinate is invalid.")
	}
	key, err := producerKey(p.identity)
	if err != nil {
		return zero, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if err = p.validFor(s); err != nil {
		return zero, err
	}
	en, err := s.readExecutionEnrollment(ctx, tx, key, r.WorkOriginID)
	if err != nil {
		return zero, err
	}
	if en.Producer != p.identity || r.ProducerRevision != en.Command.ProducerRevision {
		return zero, producerUnavailable("execution_producer_revision")
	}
	var continuationSequence uint64
	var previousOperation, rolloverCommand seam.OpaqueID
	if inv, e := readLatestWorkInvocationTx(ctx, tx, key, r.WorkOriginID, s.transcriptFiles); e == nil {
		if err = readOriginalWorkResultTx(ctx, tx, &inv, s.transcriptFiles); err != nil {
			return zero, err
		}
		if inv.Invocation.Result == nil || inv.Invocation.Result.Outcome != seam.OutcomeCompleted {
			return inv.Invocation.Command, nil
		}
		var phase, successorJSON string
		err = tx.QueryRow(ctx, "SELECT command_id,phase,COALESCE(successor_json,'') FROM conversation_context_rollovers WHERE source_operation_id=?", inv.OperationID).Scan(&rolloverCommand, &phase, &successorJSON)
		if errors.Is(err, sql.ErrNoRows) {
			return inv.Invocation.Command, nil
		}
		if err != nil {
			return zero, err
		}
		if phase != "committed" || successorJSON == "" {
			return inv.Invocation.Command, nil
		}
		var successor seam.ConversationCoordinate
		if json.Unmarshal([]byte(successorJSON), &successor) != nil || successor.ConversationID != r.Target.ConversationID || successor.StandingAgentID != r.Target.StandingAgentID {
			return zero, admissionConflict("execution_rollover_target", "The requested target differs from the committed successor.")
		}
		// The successor conversation identity is fixed by the durable rollover;
		// resolve its current head here so intervening work rebases naturally.
		r.Target, err = coordinateTx(ctx, tx, successor.ConversationID)
		if err != nil {
			return zero, err
		}
		continuationSequence = inv.Invocation.Sequence + 1
		previousOperation = seam.OpaqueID(inv.OperationID)
	} else if !isWorkInvocationMissing(e) {
		return zero, e
	}
	if en.OriginKind == "child" {
		if err = requireNoWorkOperatorStop(ctx, tx, r.WorkOriginID); err != nil {
			return zero, err
		}
		stop, stopErr := readChildStopTx(ctx, tx, p, r.WorkOriginID)
		if stopErr != nil {
			return zero, stopErr
		}
		if stop != nil {
			return zero, childStopRefusal()
		}
	}
	old, oldSeq, err := readExecutionPlan(ctx, tx, r.WorkOriginID)
	if err != nil {
		return zero, err
	}
	if old != nil {
		if old.ProducerRevision != en.Command.ProducerRevision || old.Target.StandingAgentID != en.Target.StandingAgentID || (continuationSequence == 0 && old.Target.ConversationID != en.Target.ConversationID) {
			return zero, admissionProtocol("execution_plan_scope", "The saved plan is outside enrollment scope.")
		}
		if r.PreviousCommandID != "" && r.PreviousCommandID != old.CommandID {
			return zero, admissionConflict("execution_plan_cas", "The previous plan changed.")
		}
		if continuationSequence > 1 {
			// The previous accepted invocation is complete; only its exact
			// committed rollover authorizes the next successor plan.
		} else {
			decision, e := s.checkedExecutionDecision(ctx, tx, p, old)
			if e != nil {
				return zero, e
			}
			if decision == nil || decision.Observation.Error == nil || !allowedPlanReplacement(decision.Observation.Error.Code) {
				return *old, nil
			}
			if r.PreviousCommandID == "" {
				return *old, nil
			}
		}
	} else if r.PreviousCommandID != "" {
		return zero, admissionConflict("execution_plan_cas", "The requested previous plan does not exist.")
	}
	if err = p.validator(ctx, tx, p.identity, r.ProducerRevision); err != nil {
		return zero, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The work producer resource is unavailable.")
	}
	var principal seam.OpaqueID
	if err = tx.QueryRow(ctx, "SELECT principal_id FROM conversation_principals WHERE singleton=1").Scan(&principal); err != nil {
		return zero, err
	}
	if principal != p.identity.PrincipalID {
		return zero, producerUnavailable("principal_mismatch")
	}
	origin, err := (&WorkDispatch{store: s, producer: p, command: seam.WorkDispatchCommand{WorkOriginID: r.WorkOriginID}}).loadOrigin(ctx, tx)
	if err != nil {
		return zero, err
	}
	if origin.kind != "child" {
		return zero, admissionProtocol("wake_uses_inbox", "Wake input does not have an executor plan.")
	}
	if r.Target.StandingAgentID != en.Target.StandingAgentID || (continuationSequence == 0 && r.Target.ConversationID != en.Target.ConversationID) {
		return zero, admissionConflict("execution_target_identity", "The plan target differs from enrollment.")
	}
	current, err := coordinateTx(ctx, tx, r.Target.ConversationID)
	if err != nil {
		return zero, err
	}
	if current != r.Target {
		return zero, generationStale("execution_plan_target_stale")
	}
	if err = s.validateWorkSelectionTx(ctx, tx, r.ExpectedConfigRevision, origin.binding, origin.routeModel); err != nil {
		return zero, err
	}
	var active int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM dispatch_intents WHERE conversation_id=? AND active=1", r.Target.ConversationID).Scan(&active); err != nil {
		return zero, err
	}
	if active != 0 {
		return zero, journalError(seam.CodeConversationBusy, "execution_active_owner", "The target has an active provider reservation.")
	}

	cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: r.WorkOriginID, ProducerRevision: r.ProducerRevision, Target: r.Target, ExpectedConfigRevision: r.ExpectedConfigRevision, Stream: true,
		Sequence: continuationSequence, PreviousOperationID: previousOperation, RolloverCommandID: rolloverCommand}
	if continuationSequence > 1 {
		items, _, e := s.pendingInboxTx(ctx, tx, r.Target.ConversationID, false)
		if e != nil {
			return zero, e
		}
		cmd.InboxBatch = append([]seam.InboxItem(nil), items...)
		for _, item := range items {
			cmd.InboxItems = append(cmd.InboxItems, item.ItemID)
		}
	}
	if err = checkChildResultCommandCollision(ctx, tx, cmd.CommandID); err != nil {
		return zero, err
	}
	digest, body, err := executionPlanDigest(cmd)
	if err != nil {
		return zero, err
	}
	var prior any
	if old != nil {
		prior = string(old.CommandID)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO work_execution_plans(command_id,work_origin_id,sequence,previous_command_id,command_json,request_digest,created_at) VALUES(?,?,?,?,?,?,?)`, cmd.CommandID, cmd.WorkOriginID, oldSeq+1, prior, string(body), digest, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return zero, err
	}
	if err = p.validFor(s); err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	s.log.Info("conversation.work.execution_planned", "receipt", true, "module", "conversation", "work_origin_id", cmd.WorkOriginID, "command_id", cmd.CommandID, "previous_command_id", r.PreviousCommandID, "attempt_sequence", oldSeq+1, "conversation_id", cmd.Target.ConversationID, "generation", cmd.Target.Generation, "config_revision", cmd.ExpectedConfigRevision)
	return cmd, nil
}
func allowedPlanReplacement(code seam.Code) bool {
	return code == seam.CodeGenerationStale || code == seam.CodeConfigStale || code == seam.CodeConversationBusy
}
