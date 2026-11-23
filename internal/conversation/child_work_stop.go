package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// StopChildWorkForOrigin derives the immutable revision from the exact saved
// child admission, so a missing executor enrollment cannot hide Stop.
func (s *Store) StopChildWorkForOrigin(ctx context.Context, producer *WorkProducer, commandID, origin seam.OpaqueID, causes ...seam.WorkStopCause) (seam.WorkerRosterStopReply, error) {
	if err := producer.validFor(s); err != nil {
		return seam.WorkerRosterStopReply{}, err
	}
	if !boundedIdentity(string(commandID), 512) || !boundedIdentity(string(origin), 512) {
		return seam.WorkerRosterStopReply{}, admissionProtocol("child_stop_shape", "The child stop command is invalid.")
	}
	finish, err := s.beginChildStopOperation(ctx, producer, origin)
	if err != nil {
		return seam.WorkerRosterStopReply{}, err
	}
	defer finish()
	evidence, err := s.readChildOriginEvidence(ctx, producer, origin)
	if err != nil {
		return seam.WorkerRosterStopReply{}, err
	}
	admission := evidence.Receipt
	if admission.WorkOriginID != origin || admission.Producer != producer.identity || admission.ProducerRevision <= 0 {
		return seam.WorkerRosterStopReply{}, admissionProtocol("child_stop_admission_identity", "The retained child admission does not match the requested control.")
	}
	cause := seam.WorkStopOperator
	if len(causes) > 1 {
		return seam.WorkerRosterStopReply{}, admissionProtocol("child_stop_cause", "The child stop cause is invalid.")
	}
	if len(causes) == 1 {
		cause = causes[0]
	}
	if cause != seam.WorkStopOperator && cause != seam.WorkStopParent {
		return seam.WorkerRosterStopReply{}, admissionProtocol("child_stop_cause", "The child stop cause is invalid.")
	}
	return s.stopChildWork(ctx, producer, seam.ChildStopCommand{CommandID: commandID, ChildWorkOriginID: origin, ProducerRevision: admission.ProducerRevision}, cause)
}

// StopChildWork accepts the actual scoped producer. The pre-admission receipt
// keeps its original invariant; admitted work uses the existing same-origin
// continuation fence and returns the latest accepted operation for cancellation.
func (s *Store) StopChildWork(ctx context.Context, producer *WorkProducer, command seam.ChildStopCommand) (seam.WorkerRosterStopReply, error) {
	finish, err := s.beginChildStopOperation(ctx, producer, command.ChildWorkOriginID)
	if err != nil {
		return seam.WorkerRosterStopReply{}, err
	}
	defer finish()
	return s.stopChildWork(ctx, producer, command, seam.WorkStopOperator)
}

func (s *Store) stopChildWork(ctx context.Context, producer *WorkProducer, command seam.ChildStopCommand, cause seam.WorkStopCause) (seam.WorkerRosterStopReply, error) {
	for {
		preAdmission, err := s.StopUnadmittedChild(ctx, producer, command)
		if err == nil && preAdmission.Disposition != "already_admitted" {
			return seam.WorkerRosterStopReply{Disposition: preAdmission.Disposition, Stop: preAdmission.Stop}, nil
		}
		if err == nil {
			// Re-read latest under the same boundary as successor admission.
			var stop seam.WorkOperatorStopReceipt
			var latest seam.WorkInvocation
			stop, latest, err = s.recordWorkOperatorStop(ctx, producer, command.ChildWorkOriginID)
			if err == nil {
				if stop.StopID == "" {
					return seam.WorkerRosterStopReply{Disposition: "already_finished", Invocation: &latest}, nil
				}
				return seam.WorkerRosterStopReply{Disposition: "cancel_requested", WorkStop: &stop, Invocation: &latest}, nil
			}
		}
		var pending *seam.WorkAdmissionUnsettledError
		if !errors.As(err, &pending) {
			return seam.WorkerRosterStopReply{}, err
		}
		requested, stopErr := requestPendingWorkStop(ctx, command.ChildWorkOriginID, producer.identity, cause)
		if requested {
			// The stop is recorded on the admission that is being made right now and is
			// delivered the moment it lands (deliverPendingWorkStop). That is a stop that
			// worked, so the person gets a success, not an error (gormlin:152). Only a
			// stop from a different producer is a real refusal.
			var unsettled *seam.WorkAdmissionUnsettledError
			if stopErr != nil && !errors.As(stopErr, &unsettled) {
				return seam.WorkerRosterStopReply{}, stopErr
			}
			s.log.Info("conversation.child.stop_admission_pending", "module", "conversation", "work_origin_id", command.ChildWorkOriginID,
				"operation_id", pending.OperationID, "disposition", "stop_requested",
				"effect", "the worker is being started right now; the stop is delivered as soon as it is running")
			return seam.WorkerRosterStopReply{Disposition: "stop_requested"}, nil
		}
		if err := ctx.Err(); err != nil {
			return seam.WorkerRosterStopReply{}, err
		}
	}
}
