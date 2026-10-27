package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/ledger"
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

func qualifyChildStopProducer(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, revision int64) error {
	if err := producer.validator(ctx, nil, producer.identity, revision); err != nil {
		return typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The work producer resource is unavailable.")
	}
	principal, err := joinCurrentPrincipal(ctx)
	if err != nil {
		return err
	}
	if principal != producer.identity.PrincipalID {
		return producerUnavailable("principal_mismatch")
	}
	return nil
}

// StopUnadmittedChild records a pre-admission stop or returns the exact
// provider invocation that won the admission race.
func (s *Store) StopUnadmittedChild(ctx context.Context, producer *WorkProducer, command seam.ChildStopCommand) (out seam.ChildStopReply, err error) {
	defer func() {
		if err != nil && s != nil && s.log != nil {
			s.log.Warn("conversation.child.stop_refused", "module", "conversation",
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
	if !boundedIdentity(string(command.CommandID), 512) || !boundedIdentity(string(command.ChildWorkOriginID), 512) || command.ProducerRevision <= 0 {
		return out, admissionProtocol("child_stop_shape", "The child stop command is invalid.")
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, err
	}
	st, err := s.children()
	if err != nil {
		return out, err
	}
	// One stop per child: a second request answers with the first.
	saved, err := readChildStopTx(ctx, nil, producer, command.ChildWorkOriginID)
	if err != nil {
		return out, err
	}
	if saved != nil {
		out = seam.ChildStopReply{Disposition: "stopped", Stop: saved, Replayed: true}
		s.log.Info("conversation.child.stop_existing", "module", "conversation", "child_work_origin_id", command.ChildWorkOriginID, "stop_id", saved.StopID, "operation_id", saved.OperationID, "receipt_id", saved.ReceiptID)
		return out, nil
	}
	evidence, err := s.childOriginEvidenceTx(ctx, nil, producer, command.ChildWorkOriginID)
	if err != nil {
		return out, err
	}
	if evidence.Receipt.ProducerRevision != command.ProducerRevision {
		return out, admissionConflict("child_stop_producer_revision", "The stop command does not name the original producer revision.")
	}
	invocation, invocationErr := readWorkInvocationTx(ctx, nil, key, command.ChildWorkOriginID)
	if invocationErr == nil {
		if err = qualifyChildStopProducer(ctx, nil, producer, command.ProducerRevision); err != nil {
			return out, err
		}
		out = seam.ChildStopReply{Disposition: "already_admitted", Invocation: &invocation.Invocation}
		s.log.Info("conversation.child.stop_admission_won", "module", "conversation", "child_work_origin_id", command.ChildWorkOriginID, "invocation_id", invocation.Invocation.InvocationID, "operation_id", invocation.Invocation.Accepted.OperationID)
		return out, nil
	}
	if !isWorkInvocationMissing(invocationErr) {
		return out, invocationErr
	}
	if err = qualifyChildStopProducer(ctx, nil, producer, command.ProducerRevision); err != nil {
		return out, err
	}
	receipt := seam.ChildStopReceipt{
		SchemaVersion: seam.ChildStopSchema, StopID: seam.NewOpaqueID(),
		OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(),
		Command: command, Producer: producer.identity,
		Child: evidence.Receipt.Child, Parent: evidence.Receipt.Destination,
		Outcome: seam.OutcomeCancelled, CreatedAt: time.Now().UTC(),
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	st.mu.Lock()
	st.stops[command.ChildWorkOriginID] = receipt
	st.mu.Unlock()
	s.settleChildJob(command.ChildWorkOriginID, jobfiles.StateCancelled, "stopped before provider admission")
	s.log.Info("conversation.child.stop_created", "module", "conversation", "child_work_origin_id", command.ChildWorkOriginID, "stop_id", receipt.StopID, "operation_id", receipt.OperationID, "receipt_id", receipt.ReceiptID, "producer_revision", command.ProducerRevision, "disposition", "stopped")
	return seam.ChildStopReply{Disposition: "stopped", Stop: &receipt}, nil
}
