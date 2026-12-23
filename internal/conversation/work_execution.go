package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) EnrollWorkExecution(ctx context.Context, p *WorkProducer, c seam.WorkExecutionEnroll) (out seam.WorkExecutionEnrollment, err error) {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	if err = p.validFor(s); err != nil {
		return out, err
	}
	workAdmitMu.Lock()
	defer workAdmitMu.Unlock()
	out, err = s.enrollWorkExecution(ctx, p, c)
	if err != nil {
		cause := err
		finishAfterStateNotifications(ctx, func() {
			refusalLog(s.log, cause, "conversation.work.execution_enroll_refused", "module", "conversation", "work_origin_id", c.WorkOriginID, "code", admissionErrorCode(cause), "cause_type", admissionErrorCause(cause))
		})
		return out, err
	}
	if err = p.validFor(s); err != nil {
		return out, err
	}
	completed := out
	finishAfterStateNotifications(ctx, func() {
		s.log.Info("conversation.work.execution_enrolled", "module", "conversation", "work_origin_id", completed.Command.WorkOriginID, "sequence", completed.Sequence, "origin_kind", completed.OriginKind, "conversation_id", completed.Target.ConversationID, "config_revision", completed.Command.ExpectedConfigRevision)
	})
	return out, nil
}

// ReadWorkExecution reads one execution snapshot: enrollment, plan, decision,
// invocation and result observations.
func (s *Store) ReadWorkExecution(ctx context.Context, p *WorkProducer, origin seam.OpaqueID) (out seam.WorkExecutionSnapshot, err error) {
	if s == nil {
		return out, producerUnavailable("execution_store_missing")
	}
	if err = p.validFor(s); err != nil {
		return out, err
	}
	out.Enrollment, err = s.readExecutionEnrollment(origin)
	if err != nil {
		return out, err
	}
	if rec, ok := WorkExecutionAbandonedOf(origin); ok {
		out.Abandoned = &rec
	}
	if err = pendingWorkAdmissionError(origin); err != nil {
		return out, err
	}
	if out.Enrollment.OriginKind == "child" {
		out.Stop, err = readChildStop(ctx, p, origin)
		if err != nil {
			return out, err
		}
		out.OperatorStop, err = readWorkOperatorStop(ctx, p, origin)
		if err != nil {
			return out, err
		}
	}
	out.CurrentTarget, err = readCoordinate(ctx, out.Enrollment.Target.ConversationID)
	if err != nil {
		return out, err
	}
	_, out.Active, err = joinActiveDispatch(ctx, out.CurrentTarget.ConversationID)
	if err != nil {
		return out, err
	}
	if err = s.readExecutionInvocation(ctx, origin, &out); err != nil {
		return out, err
	}
	if err = s.readOpenTaskTurn(ctx, origin, &out); err != nil {
		return out, err
	}
	out.Plan, _, err = readExecutionPlan(ctx, origin)
	if err != nil {
		return out, err
	}
	out.Decision, err = s.checkedExecutionDecision(ctx, p, out.Plan)
	if err != nil {
		return out, err
	}
	if err = p.validFor(s); err != nil {
		return out, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	if len(raw) > 16<<20 {
		return seam.WorkExecutionSnapshot{}, admissionProtocol("execution_bounds", "The execution snapshot exceeds its bound.")
	}
	return out, nil
}

// readExecutionInvocation observes only the process's latest invocation facts.
func (s *Store) readExecutionInvocation(ctx context.Context, origin seam.OpaqueID, out *seam.WorkExecutionSnapshot) error {
	inv, err := readLatestWorkInvocation(ctx, origin)
	if isWorkInvocationMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = readOriginalWorkResult(ctx, &inv); err != nil {
		return err
	}
	out.Invocation = &inv.Invocation
	return s.applyExecutionRollover(ctx, out, inv)
}

// readOpenTaskTurn folds an open Jobs turn into the snapshot: the origin owes
// its task another turn, in the conversation the last one ran in. A turn that
// is running, or that a rollover continues, is not one.
func (s *Store) readOpenTaskTurn(ctx context.Context, origin seam.OpaqueID, out *seam.WorkExecutionSnapshot) error {
	if out.RolloverCommandID != "" || (out.Invocation != nil && out.Invocation.Result == nil) {
		return nil
	}
	st, err := s.children()
	if err != nil {
		return err
	}
	open, ok := st.openTaskTurn(origin)
	if !ok {
		return nil
	}
	target, err := openTurnTarget(ctx, origin, out.Enrollment.Target)
	if err != nil {
		return err
	}
	out.OpenTurn, out.CurrentTarget = open.TaskTurn, target
	_, out.Active, err = joinActiveDispatch(ctx, target.ConversationID)
	return err
}

// applyExecutionRollover folds the latest invocation's context rollover into
// the snapshot: a pending handoff, or the committed successor as the target.
func (s *Store) applyExecutionRollover(ctx context.Context, out *seam.WorkExecutionSnapshot, inv workInvocationStored) error {
	command, found, err := joinRolloverCommandBySource(ctx, seam.OpaqueID(inv.OperationID))
	if err != nil || !found {
		return err
	}
	rollover, err := readContextRollover(ctx, command)
	if err != nil {
		return err
	}
	out.RolloverCommandID = rollover.CommandID
	switch rollover.Phase {
	case "started", "handoff_ready":
		out.RolloverPending = true
	case "committed":
		standing := out.Enrollment.Target.StandingAgentID
		if standing == "" {
			standing = out.CurrentTarget.StandingAgentID
		}
		if rollover.Successor == nil || rollover.Successor.ConversationID == "" || rollover.Successor.StandingAgentID != standing {
			return admissionProtocol("work_rollover_successor", "The committed work successor is invalid.")
		}
		if workRolloverSettlementPending(rollover.CommandID) {
			out.RolloverPending = true
			return nil
		}
		successor, e := readCoordinate(ctx, rollover.Successor.ConversationID)
		if e != nil {
			return e
		}
		if successor.StandingAgentID != rollover.Successor.StandingAgentID {
			return admissionProtocol("work_rollover_successor", "The committed work successor is unavailable.")
		}
		out.CurrentTarget = successor
		_, out.Active, err = joinActiveDispatch(ctx, successor.ConversationID)
		return err
	}
	return nil
}

// A committed fact can precede successor setup and inbox rehome. The exact
// command remains pending until those steps have settled.
func workRolloverSettlementPending(command seam.OpaqueID) bool {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	r := hub.rollovers[command]
	return r != nil && r.settling
}

func workRolloverSettlementRetry() error {
	return journalError(seam.CodeConversationBusy, "work_rollover_settlement_pending", "The continued conversation is still being prepared. Wait for it to be ready, then retry the same work.")
}
