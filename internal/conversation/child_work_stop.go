package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// StopChildWorkForOrigin derives the immutable revision from the exact child
// assignment, so missing executor enrollment cannot hide Stop.
func (s *Store) StopChildWorkForOrigin(ctx context.Context, producer *WorkProducer, commandID, origin seam.OpaqueID, causes ...seam.WorkStopCause) (seam.WorkerRosterStopReply, error) {
	cause := seam.WorkStopOperator
	if len(causes) == 1 {
		cause = causes[0]
	}
	if len(causes) > 1 || (cause != seam.WorkStopOperator && cause != seam.WorkStopParent) {
		return seam.WorkerRosterStopReply{}, admissionProtocol("child_stop_cause", "The child stop cause is invalid.")
	}
	return s.stopChildWork(ctx, producer, seam.ChildStopCommand{CommandID: commandID, ChildWorkOriginID: origin}, cause, true)
}

func (s *Store) StopChildWork(ctx context.Context, producer *WorkProducer, command seam.ChildStopCommand) (seam.WorkerRosterStopReply, error) {
	return s.stopChildWork(ctx, producer, command, seam.WorkStopOperator, false)
}

// liveChildStopAdmission reads only this Store's assignment projection and the
// exact origin's invocation boundary. The retained path handles other children.
func (s *Store) liveChildStopAdmission(st *childState, origin seam.OpaqueID) (seam.ChildAdmission, bool) {
	st.mu.Lock()
	rec, found := st.origins[origin]
	st.mu.Unlock()
	if !found {
		return seam.ChildAdmission{}, false
	}
	return rec.Admission, workInvocationPresent(origin)
}

func (s *Store) stopChildWork(ctx context.Context, producer *WorkProducer, command seam.ChildStopCommand, cause seam.WorkStopCause, deriveRevision bool) (seam.WorkerRosterStopReply, error) {
	var out seam.WorkerRosterStopReply
	if err := producer.validFor(s); err != nil {
		return out, err
	}
	origin := command.ChildWorkOriginID
	if !boundedIdentity(string(command.CommandID), 512) || !boundedIdentity(string(origin), 512) || (!deriveRevision && command.ProducerRevision <= 0) {
		return out, admissionProtocol("child_stop_shape", "The child stop command is invalid.")
	}
	st, err := s.childStateEntry()
	if err != nil {
		return out, err
	}
	started := time.Now()
	for {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		admission, live := s.liveChildStopAdmission(st, origin)
		if live {
			if admission.WorkOriginID != origin || admission.Producer != producer.identity || admission.ProducerRevision <= 0 ||
				(!deriveRevision && command.ProducerRevision != admission.ProducerRevision) {
				return out, admissionProtocol("child_stop_admission_identity", "The child admission does not match the requested control.")
			}
			finish, err := beginPendingSensitiveChildControl(st.root, origin)
			if err != nil {
				return out, err
			}
			stop, latest, err := s.recordWorkOperatorStop(ctx, producer, admission)
			if err != nil && !isWorkInvocationMissing(err) {
				reply, retry, stopErr := s.stopPendingChild(ctx, producer, command, cause, err)
				finish()
				if !retry {
					return reply, stopErr
				}
				continue
			}
			finish()
			if err == nil {
				disposition := "already_finished"
				if stop.StopID != "" {
					disposition = "cancel_requested"
					out.WorkStop = &stop
				}
				childLog(s).Info("conversation.child.stop_invocation_qualified", "module", "conversation", "command_id", command.CommandID,
					"work_origin_id", origin, "operation_id", latest.Accepted.OperationID, "disposition", disposition,
					"elapsed_ms", time.Since(started).Milliseconds())
				out.Disposition, out.Invocation = disposition, &latest
				return out, nil
			}
			continue // admission settled without publishing an invocation
		}
		preAdmission, err := s.stopUnadmittedChild(ctx, producer, command, nil, deriveRevision)
		if err == nil {
			if preAdmission.Disposition == "already_admitted" {
				// Admission won while the retained assignment was being checked.
				if _, live := s.liveChildStopAdmission(st, origin); !live {
					return out, conversationMissing("work_origin_missing")
				}
				continue
			}
			return seam.WorkerRosterStopReply{Disposition: preAdmission.Disposition, Stop: preAdmission.Stop}, nil
		}
		if reply, retry, stopErr := s.stopPendingChild(ctx, producer, command, cause, err); !retry {
			return reply, stopErr
		}
	}
}

func (s *Store) stopPendingChild(ctx context.Context, producer *WorkProducer, command seam.ChildStopCommand, cause seam.WorkStopCause, err error) (seam.WorkerRosterStopReply, bool, error) {
	var pending *seam.WorkAdmissionUnsettledError
	if !errors.As(err, &pending) {
		return seam.WorkerRosterStopReply{}, false, err
	}
	requested, stopErr := requestPendingWorkStop(ctx, command.ChildWorkOriginID, producer.identity, cause)
	if !requested {
		return seam.WorkerRosterStopReply{}, true, nil
	}
	if stopErr != nil && !errors.As(stopErr, &pending) {
		return seam.WorkerRosterStopReply{}, false, stopErr
	}
	childLog(s).Info("conversation.child.stop_admission_pending", "module", "conversation", "work_origin_id", command.ChildWorkOriginID,
		"command_id", command.CommandID, "operation_id", pending.OperationID, "disposition", "stop_requested",
		"effect", "the exact admission owns delivery while it settles")
	return seam.WorkerRosterStopReply{Disposition: "stop_requested"}, false, nil
}
