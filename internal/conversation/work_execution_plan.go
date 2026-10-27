package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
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
	workAdmitMu.Lock()
	defer workAdmitMu.Unlock()
	if err = p.validFor(s); err != nil {
		return zero, err
	}
	en, err := s.readExecutionEnrollment(ctx, nil, key, r.WorkOriginID)
	if err != nil {
		return zero, err
	}
	if en.Producer != p.identity || r.ProducerRevision != en.Command.ProducerRevision {
		return zero, producerUnavailable("execution_producer_revision")
	}
	var continuationSequence uint64
	var previousOperation, rolloverCommand seam.OpaqueID
	if inv, e := readLatestWorkInvocationTx(ctx, nil, key, r.WorkOriginID); e == nil {
		if err = readOriginalWorkResultTx(ctx, nil, &inv); err != nil {
			return zero, err
		}
		if inv.Invocation.Result == nil || inv.Invocation.Result.Outcome != seam.OutcomeCompleted {
			return inv.Invocation.Command, nil
		}
		command, found, rerr := joinRolloverCommandBySource(ctx, seam.OpaqueID(inv.OperationID))
		if rerr != nil {
			return zero, rerr
		}
		if !found {
			return inv.Invocation.Command, nil
		}
		rollover, rerr := readContextRolloverTx(ctx, nil, command)
		if rerr != nil {
			return zero, rerr
		}
		rolloverCommand = rollover.CommandID
		if rollover.Phase != "committed" || rollover.Successor == nil {
			return inv.Invocation.Command, nil
		}
		successor := *rollover.Successor
		if successor.ConversationID != r.Target.ConversationID || successor.StandingAgentID != r.Target.StandingAgentID {
			return zero, admissionConflict("execution_rollover_target", "The requested target differs from the committed successor.")
		}
		// The successor conversation identity is fixed by the rollover;
		// resolve its current head here so intervening work rebases naturally.
		r.Target, err = coordinateTx(ctx, nil, successor.ConversationID)
		if err != nil {
			return zero, err
		}
		continuationSequence = inv.Invocation.Sequence + 1
		previousOperation = seam.OpaqueID(inv.OperationID)
	} else if !isWorkInvocationMissing(e) {
		return zero, e
	}
	if en.OriginKind == "child" {
		if err = requireNoWorkOperatorStop(ctx, nil, r.WorkOriginID); err != nil {
			return zero, err
		}
		stop, stopErr := readChildStopTx(ctx, nil, p, r.WorkOriginID)
		if stopErr != nil {
			return zero, stopErr
		}
		if stop != nil {
			return zero, childStopRefusal()
		}
	}
	old, oldSeq, err := readExecutionPlan(ctx, nil, r.WorkOriginID)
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
		if continuationSequence <= 1 {
			decision, e := s.checkedExecutionDecision(ctx, nil, p, old)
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
	if err = p.validator(ctx, nil, p.identity, r.ProducerRevision); err != nil {
		return zero, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The work producer resource is unavailable.")
	}
	principal, err := joinPrincipalID(ctx)
	if err != nil {
		return zero, err
	}
	if principal != p.identity.PrincipalID {
		return zero, producerUnavailable("principal_mismatch")
	}
	origin, err := (&WorkDispatch{store: s, producer: p, command: seam.WorkDispatchCommand{WorkOriginID: r.WorkOriginID}}).loadOrigin(ctx, nil)
	if err != nil {
		return zero, err
	}
	if origin.kind != "child" {
		return zero, admissionProtocol("wake_uses_inbox", "Wake input does not have an executor plan.")
	}
	if r.Target.StandingAgentID != en.Target.StandingAgentID || (continuationSequence == 0 && r.Target.ConversationID != en.Target.ConversationID) {
		return zero, admissionConflict("execution_target_identity", "The plan target differs from enrollment.")
	}
	current, err := coordinateTx(ctx, nil, r.Target.ConversationID)
	if err != nil {
		return zero, err
	}
	if current != r.Target {
		return zero, generationStale("execution_plan_target_stale")
	}
	if err = s.validateWorkSelectionTx(ctx, nil, r.ExpectedConfigRevision, origin.binding, origin.routeModel); err != nil {
		return zero, err
	}
	if _, active, aerr := joinActiveDispatch(ctx, r.Target.ConversationID); aerr != nil {
		return zero, aerr
	} else if active {
		return zero, journalError(seam.CodeConversationBusy, "execution_active_owner", "The target has an active provider reservation.")
	}

	cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: r.WorkOriginID, ProducerRevision: r.ProducerRevision, Target: r.Target, ExpectedConfigRevision: r.ExpectedConfigRevision, Stream: true,
		Sequence: continuationSequence, PreviousOperationID: previousOperation, RolloverCommandID: rolloverCommand}
	if continuationSequence > 1 {
		items, _, e := s.pendingInboxTx(ctx, nil, r.Target.ConversationID, false)
		if e != nil {
			return zero, e
		}
		cmd.InboxBatch = append([]seam.InboxItem(nil), items...)
		for _, item := range items {
			cmd.InboxItems = append(cmd.InboxItems, item.ItemID)
		}
	}
	if err = checkChildResultCommandCollision(ctx, nil, cmd.CommandID); err != nil {
		return zero, err
	}
	if err = validateExecutionPlanShape(cmd); err != nil {
		return zero, err
	}
	work.mu.Lock()
	work.plans[cmd.WorkOriginID] = append(work.plans[cmd.WorkOriginID], cmd)
	work.planCommands[cmd.CommandID] = cmd.WorkOriginID
	work.mu.Unlock()
	if err = p.validFor(s); err != nil {
		return zero, err
	}
	s.log.Info("conversation.work.execution_planned", "module", "conversation", "work_origin_id", cmd.WorkOriginID, "command_id", cmd.CommandID, "previous_command_id", r.PreviousCommandID, "attempt_sequence", oldSeq+1, "conversation_id", cmd.Target.ConversationID, "generation", cmd.Target.Generation, "config_revision", cmd.ExpectedConfigRevision)
	return cmd, nil
}
func allowedPlanReplacement(code seam.Code) bool {
	return code == seam.CodeGenerationStale || code == seam.CodeConfigStale || code == seam.CodeConversationBusy
}
