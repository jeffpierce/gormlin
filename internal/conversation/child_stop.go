package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// childStopRefusal is the one authoritative refusal for a stopped origin.
func childStopRefusal() error {
	return seam.TypedError{
		Code: seam.CodeCancelled, Phase: seam.PhaseCancellation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: "The child was stopped before provider admission.",
		UnderlyingCause: seam.UnderlyingCause{
			Source: "internal/conversation", Type: "child_stopped_before_admission",
		},
	}
}

func qualifyChildStopProducer(ctx context.Context, producer *WorkProducer, revision int64) error {
	if err := producer.validator(ctx, producer.identity, revision); err != nil {
		return typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The work producer resource is unavailable.")
	}
	return nil
}

// StopUnadmittedChild records a pre-admission stop or returns the exact
// provider invocation that won the admission race.
func (s *Store) StopUnadmittedChild(ctx context.Context, producer *WorkProducer, command seam.ChildStopCommand) (out seam.ChildStopReply, err error) {
	return s.stopUnadmittedChild(ctx, producer, command, nil, false)
}

// StopUnadmittedChildWithGuard qualifies a successor's control authority at
// the exact process-local Stop commit; no lifecycle lease spans settlement.
func (s *Store) StopUnadmittedChildWithGuard(ctx context.Context, producer *WorkProducer, command seam.ChildStopCommand, guard ChildControlGuard) (seam.ChildStopReply, error) {
	if guard == nil {
		return seam.ChildStopReply{}, admissionProtocol("child_control_guard_missing", "The child control authority cannot be verified.")
	}
	return s.stopUnadmittedChild(ctx, producer, command, guard, false)
}

func (s *Store) stopUnadmittedChild(ctx context.Context, producer *WorkProducer, command seam.ChildStopCommand, guard ChildControlGuard, deriveRevision bool) (out seam.ChildStopReply, err error) {
	defer func() {
		if err != nil && s != nil && s.log != nil {
			refusalLog(s.log, err, "conversation.child.stop_refused", "module", "conversation",
				"child_work_origin_id", safeLogID(command.ChildWorkOriginID),
				"command_id", safeLogID(command.CommandID), "producer_revision", command.ProducerRevision,
				"code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		}
	}()
	if producer == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if !boundedIdentity(string(command.CommandID), 512) || !boundedIdentity(string(command.ChildWorkOriginID), 512) || (!deriveRevision && command.ProducerRevision <= 0) {
		return out, admissionProtocol("child_stop_shape", "The child stop command is invalid.")
	}
	st, err := s.childStateEntry()
	if err != nil {
		return out, err
	}
	origin := command.ChildWorkOriginID
	finish, err := s.beginChildStopOperation(ctx, st, origin)
	if err != nil {
		return out, err
	}
	defer finish()
	assignment, err := s.readChildStopAssignment(st, origin)
	if err != nil {
		return out, err
	}
	admission := assignment.admission
	if admission.Producer != producer.identity {
		return out, admissionProtocol("child_result_producer_mismatch", "The child assignment belongs to a different work producer.")
	}
	if deriveRevision {
		command.ProducerRevision = admission.ProducerRevision
	}
	if command.ProducerRevision != admission.ProducerRevision {
		return out, admissionProtocol("child_stop_admission_identity", "The retained child admission does not match the requested control.")
	}
	saved := st.childStopReceipt(origin)
	if assignment.archived {
		st.mu.Lock()
		_, recovered := st.recoveredOrigins[origin]
		st.mu.Unlock()
		if !recovered || saved == nil || saved.Producer != producer.identity || assignment.state != jobfiles.StateCancelled {
			return out, admissionConflict("child_archived_recovery", "The retained child assignment is archived. Unarchive it before requesting new child control.")
		}
		if err := s.checkChildControlGuard(ctx, origin, guard); err != nil {
			return out, err
		}
		return seam.ChildStopReply{Disposition: "stopped", Stop: saved}, nil
	}
	// One stop per child: a second request answers with the first.
	saved, err = readQualifiedChildStopReceipt(ctx, st, producer.identity, origin)
	if err != nil {
		return out, err
	}
	if saved != nil {
		if err := s.checkChildControlGuard(ctx, command.ChildWorkOriginID, guard); err != nil {
			return out, err
		}
		if err := s.settleStoppedChildAssignment(ctx, origin, assignment); err != nil {
			return seam.ChildStopReply{}, err
		}
		out = seam.ChildStopReply{Disposition: "stopped", Stop: saved}
		s.log.Info("conversation.child.stop_existing", "module", "conversation", "child_work_origin_id", command.ChildWorkOriginID, "stop_id", saved.StopID, "operation_id", saved.OperationID, "receipt_id", saved.ReceiptID)
		return out, nil
	}
	invocation, invocationErr := readWorkInvocation(ctx, command.ChildWorkOriginID)
	if invocationErr == nil {
		if err = qualifyChildStopProducer(ctx, producer, command.ProducerRevision); err != nil {
			return out, err
		}
		if err := s.checkChildControlGuard(ctx, command.ChildWorkOriginID, guard); err != nil {
			return out, err
		}
		out = seam.ChildStopReply{Disposition: "already_admitted", Invocation: &invocation.Invocation}
		s.log.Info("conversation.child.stop_admission_won", "module", "conversation", "child_work_origin_id", command.ChildWorkOriginID, "invocation_id", invocation.Invocation.InvocationID, "operation_id", invocation.Invocation.Accepted.OperationID)
		return out, nil
	}
	if !isWorkInvocationMissing(invocationErr) {
		return out, invocationErr
	}
	if err = qualifyChildStopProducer(ctx, producer, command.ProducerRevision); err != nil {
		return out, err
	}
	receipt := seam.ChildStopReceipt{
		SchemaVersion: seam.ChildStopSchema, StopID: seam.NewOpaqueID(),
		OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(),
		Command: command, Producer: producer.identity,
		Child: admission.Child, Parent: admission.Destination,
		Outcome: seam.OutcomeCancelled, CreatedAt: time.Now().UTC(),
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	out, created, err := commitUnadmittedStop(ctx, st, producer, receipt, guard)
	if err != nil {
		return seam.ChildStopReply{}, err
	}
	if !created {
		if out.Stop != nil {
			if err := s.settleStoppedChildAssignment(ctx, origin, assignment); err != nil {
				return seam.ChildStopReply{}, err
			}
			s.log.Info("conversation.child.stop_existing", "module", "conversation", "child_work_origin_id", command.ChildWorkOriginID, "stop_id", out.Stop.StopID, "operation_id", out.Stop.OperationID, "receipt_id", out.Stop.ReceiptID)
		} else {
			s.log.Info("conversation.child.stop_admission_won", "module", "conversation", "child_work_origin_id", command.ChildWorkOriginID, "invocation_id", out.Invocation.InvocationID, "operation_id", out.Invocation.Accepted.OperationID)
		}
		return out, nil
	}
	if err := s.settleStoppedChildAssignment(ctx, origin, assignment); err != nil {
		return seam.ChildStopReply{}, err
	}
	s.log.Info("conversation.child.stop_created", "module", "conversation", "child_work_origin_id", command.ChildWorkOriginID, "stop_id", receipt.StopID, "operation_id", receipt.OperationID, "receipt_id", receipt.ReceiptID, "producer_revision", command.ProducerRevision, "disposition", "stopped")
	return seam.ChildStopReply{Disposition: "stopped", Stop: &receipt}, nil
}

// settleStoppedChildAssignment marks a stopped child's job cancelled. A child
// of an earlier run whose job had already ended keeps how it ended: a Stop in
// this process stopped nothing of it.
func (s *Store) settleStoppedChildAssignment(ctx context.Context, origin seam.OpaqueID, assignment childStopAssignment) error {
	if assignment.boot && childJobStateFinished(assignment.state) {
		childLog(s).Info("conversation.child.stop_kept_finished_job", "module", "conversation", "child_work_origin_id", origin, "job_state", assignment.state,
			"effect", "the stop is recorded in this process; the job keeps its ended state")
		return nil
	}
	if err := s.settleChildJobContext(ctx, origin, jobfiles.StateCancelled, "stopped before provider admission"); err != nil {
		return fmt.Errorf("child Stop was recorded locally, but assignment settlement could not be verified; retry the same Stop: %w", err)
	}
	return nil
}
