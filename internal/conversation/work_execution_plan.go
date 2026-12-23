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
	workAdmitMu.Lock()
	defer workAdmitMu.Unlock()
	if err := p.validFor(s); err != nil {
		return zero, err
	}
	en, err := s.readExecutionEnrollment(r.WorkOriginID)
	if err != nil {
		return zero, err
	}
	if err = pendingWorkAdmissionError(r.WorkOriginID); err != nil {
		return zero, err
	}
	var next workContinuation
	if r.HostInput != "" {
		s.awaitInboxRestore(ctx) // a steer queued before a restart takes the place of the host message too
		next, err = s.planTaskTurn(ctx, r, en.Target)
	} else {
		next, err = planRolloverSuccessor(ctx, r)
	}
	if err != nil {
		return zero, err
	}
	if next.accepted != nil {
		return *next.accepted, nil
	}
	if next.sequence > 1 {
		r.Target = next.target
	}
	if en.OriginKind == "child" {
		if err = requireNoWorkOperatorStop(ctx, r.WorkOriginID); err != nil {
			return zero, err
		}
		stop, stopErr := readChildStop(ctx, p, r.WorkOriginID)
		if stopErr != nil {
			return zero, stopErr
		}
		if stop != nil {
			return zero, childStopRefusal()
		}
	}
	// An accepted invocation was already returned above, so an existing plan
	// here is unaccepted intent. A plan nothing has answered yet is still the
	// same intent and is returned as it is; naming an answered plan asks for a
	// new command, whatever its refusal said.
	old, oldSeq, err := readExecutionPlan(ctx, r.WorkOriginID)
	if err != nil {
		return zero, err
	}
	if old != nil && next.sequence == 0 {
		decision, e := s.checkedExecutionDecision(ctx, p, old)
		if e != nil {
			return zero, e
		}
		if decision == nil || decision.Observation.Error == nil || r.PreviousCommandID == "" {
			return *old, nil
		}
	}
	if old == nil && r.PreviousCommandID != "" {
		return zero, admissionConflict("execution_plan_cas", "The requested previous plan does not exist.")
	}
	if err = p.validator(ctx, p.identity, r.ProducerRevision); err != nil {
		return zero, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The work producer resource is unavailable.")
	}
	origin, err := (&WorkDispatch{store: s, producer: p, command: seam.WorkDispatchCommand{WorkOriginID: r.WorkOriginID}}).loadOrigin(ctx)
	if err != nil {
		return zero, err
	}
	if origin.kind != "child" {
		return zero, admissionProtocol("wake_uses_inbox", "Wake input does not have an executor plan.")
	}
	if r.Target.StandingAgentID != en.Target.StandingAgentID || (next.sequence == 0 && r.Target.ConversationID != en.Target.ConversationID) {
		return zero, admissionConflict("execution_target_identity", "The plan target differs from enrollment.")
	}
	current, err := readCoordinate(ctx, r.Target.ConversationID)
	if err != nil {
		return zero, err
	}
	if current != r.Target {
		return zero, generationStale("execution_plan_target_stale")
	}
	if err = s.validateWorkSelection(ctx, r.ExpectedConfigRevision, origin.binding, origin.routeModel); err != nil {
		return zero, err
	}
	if _, active, aerr := joinActiveDispatch(ctx, r.Target.ConversationID); aerr != nil {
		return zero, aerr
	} else if active {
		return zero, journalError(seam.CodeConversationBusy, "execution_active_owner", "The target has an active provider reservation.")
	}

	cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: r.WorkOriginID, ProducerRevision: r.ProducerRevision, Target: r.Target, ExpectedConfigRevision: r.ExpectedConfigRevision, Stream: true,
		Sequence: next.sequence, PreviousOperationID: next.previous, RolloverCommandID: next.rollover, HostInput: r.HostInput}
	if next.sequence > 1 {
		items, _, e := s.pendingInbox(ctx, r.Target.ConversationID, false)
		if e != nil {
			return zero, e
		}
		cmd.InboxBatch = append([]seam.InboxItem(nil), items...)
		for _, item := range items {
			cmd.InboxItems = append(cmd.InboxItems, item.ItemID)
			if !item.IsHostImageNote() && !r.HostInputStays {
				cmd.HostInput = "" // what waits for the worker is this turn's input, instead of the host's message
			}
		}
		if r.HostInput != "" {
			if cmd.Carried, err = s.carriedInput(ctx, r.WorkOriginID, r.Target.ConversationID); err != nil {
				return zero, err
			}
			if len(cmd.Carried) != 0 && !r.HostInputStays {
				cmd.HostInput = ""
			}
		}
	}
	if err = checkChildResultCommandCollision(ctx, cmd.CommandID); err != nil {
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
