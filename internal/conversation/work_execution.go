package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) EnrollWorkExecution(ctx context.Context, p *WorkProducer, c seam.WorkExecutionEnroll) (out seam.WorkExecutionEnrollment, err error) {
	if err = p.validFor(s); err != nil {
		return out, err
	}
	workAdmitMu.Lock()
	defer workAdmitMu.Unlock()
	out, err = s.enrollWorkExecutionTx(ctx, nil, p, c)
	if err != nil {
		s.log.Warn("conversation.work.execution_enroll_refused", "module", "conversation", "work_origin_id", c.WorkOriginID, "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		return out, err
	}
	if err = p.validFor(s); err != nil {
		return out, err
	}
	s.log.Info("conversation.work.execution_enrolled", "module", "conversation", "work_origin_id", out.Command.WorkOriginID, "sequence", out.Sequence, "origin_kind", out.OriginKind, "conversation_id", out.Target.ConversationID, "config_revision", out.Command.ExpectedConfigRevision)
	return out, nil
}

func (s *Store) ReadWorkExecution(ctx context.Context, p *WorkProducer, origin seam.OpaqueID) (out seam.WorkExecutionSnapshot, err error) {
	return s.ReadWorkExecutionTx(ctx, nil, p, origin)
}

// ReadWorkExecutionTx reads one execution snapshot: enrollment, plan,
// decision, invocation and result observations. The transaction parameter is
// retained for callers that still pass one; the state is in process.
func (s *Store) ReadWorkExecutionTx(ctx context.Context, _ *ledger.ReadTx, p *WorkProducer, origin seam.OpaqueID) (out seam.WorkExecutionSnapshot, err error) {
	if s == nil {
		return out, producerUnavailable("execution_store_missing")
	}
	if err = p.validFor(s); err != nil {
		return out, err
	}
	key, err := producerKey(p.identity)
	if err != nil {
		return out, err
	}
	out.Enrollment, err = s.readExecutionEnrollment(ctx, nil, key, origin)
	if err != nil {
		return out, err
	}
	if out.Enrollment.Producer != p.identity {
		return out, producerUnavailable("producer_scope_mismatch")
	}
	if out.Enrollment.OriginKind == "child" {
		out.Stop, err = readChildStopTx(ctx, nil, p, origin)
		if err != nil {
			return out, err
		}
		out.OperatorStop, err = readWorkOperatorStopTx(ctx, nil, p, origin)
		if err != nil {
			return out, err
		}
	}
	out.CurrentTarget, err = coordinateTx(ctx, nil, out.Enrollment.Target.ConversationID)
	if err != nil {
		return out, err
	}
	if out.CurrentTarget.StandingAgentID != out.Enrollment.Target.StandingAgentID {
		return out, generationStale("execution_target_identity")
	}
	_, out.Active, err = joinActiveDispatch(ctx, out.CurrentTarget.ConversationID)
	if err != nil {
		return out, err
	}
	if inv, e := readLatestWorkInvocationTx(ctx, nil, key, origin); e == nil {
		if err = readOriginalWorkResultTx(ctx, nil, &inv); err != nil {
			return out, err
		}
		out.Invocation = &inv.Invocation
		if err = s.applyExecutionRollover(ctx, &out, inv); err != nil {
			return out, err
		}
	} else if !isWorkInvocationMissing(e) {
		return out, e
	}
	out.Plan, _, err = readExecutionPlan(ctx, nil, origin)
	if err != nil {
		return out, err
	}
	if out.Plan != nil && (out.Plan.ProducerRevision != out.Enrollment.Command.ProducerRevision || out.Plan.Target.StandingAgentID != out.CurrentTarget.StandingAgentID) {
		return out, admissionProtocol("execution_plan_scope", "The plan is outside its enrollment scope.")
	}
	out.Decision, err = s.checkedExecutionDecision(ctx, nil, p, out.Plan)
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

// applyExecutionRollover folds the latest invocation's context rollover into
// the snapshot: a pending handoff, or the committed successor as the target.
func (s *Store) applyExecutionRollover(ctx context.Context, out *seam.WorkExecutionSnapshot, inv workInvocationStored) error {
	command, found, err := joinRolloverCommandBySource(ctx, seam.OpaqueID(inv.OperationID))
	if err != nil || !found {
		return err
	}
	rollover, err := readContextRolloverTx(ctx, nil, command)
	if err != nil {
		return err
	}
	out.RolloverCommandID = rollover.CommandID
	switch rollover.Phase {
	case "started", "handoff_ready":
		out.RolloverPending = true
	case "committed":
		if rollover.Successor == nil || rollover.Successor.ConversationID == "" || rollover.Successor.StandingAgentID != out.Enrollment.Target.StandingAgentID {
			return admissionProtocol("work_rollover_successor", "The committed work successor is invalid.")
		}
		successor, e := coordinateTx(ctx, nil, rollover.Successor.ConversationID)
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
