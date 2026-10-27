package jobs

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const detachAction = "detach"

// TransferWaiter hands a foreground job's result delivery to the parent's
// inbox: the waiter becomes transferred in the job file, so the parent is
// still told if Gormlin stops before the job ends.
func (s *Store) TransferWaiter(_ context.Context, command seam.JobDetachCommand, owner seam.HostProcessIdentity) (seam.JobDetachAdmission, error) {
	if err := validateDetach(command); err != nil {
		return seam.JobDetachAdmission{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.load(command.Target.JobTarget)
	if err != nil {
		return seam.JobDetachAdmission{}, err
	}
	job := b.Record
	if i := s.findAction(job.JobTarget, command.CommandID); i >= 0 && s.actions[job.JobTarget][i].Receipt.Action == detachAction {
		waiter, waiterErr := waiterOf(b, command.Target.WaiterID)
		if waiterErr != nil {
			return seam.JobDetachAdmission{}, waiterErr
		}
		return seam.JobDetachAdmission{Job: job, Waiter: waiter, Action: s.actions[job.JobTarget][i], Replayed: true}, nil
	}
	if !sameOwner(job.Owner, owner) || job.Producer.PrincipalID != command.Actor.Endpoint.PrincipalID || job.Producer.HostID != command.Actor.Endpoint.HostID {
		return seam.JobDetachAdmission{}, jobErr(seam.CodeJobDenied, "detach actor or owner does not match job admission")
	}
	waiter, err := waiterOf(b, command.Target.WaiterID)
	if err != nil {
		return seam.JobDetachAdmission{}, err
	}
	if job.State == seam.JobTerminal || waiter.State == seam.JobWaiterTerminal {
		action := newDetachAction(command, job, seam.JobActionCompletedBeforeDetach, "terminal_before_detach")
		if err = s.addAction(job.JobTarget, action); err != nil {
			return seam.JobDetachAdmission{}, err
		}
		return seam.JobDetachAdmission{Job: job, Waiter: waiter, Action: action}, nil
	}
	if waiter.State != seam.JobWaiterAttached {
		return seam.JobDetachAdmission{}, jobErr(seam.CodeJobConflict, "foreground waiter is already transferred")
	}
	if job.CancelRequested || job.ShutdownRequested {
		return seam.JobDetachAdmission{}, jobErr(seam.CodeJobDenied, "job cancellation or shutdown already fences detach")
	}
	action := newDetachAction(command, job, seam.JobActionDetached, "waiter_transferred")
	waiter.State, waiter.TransferCommandID, waiter.TransferReceiptID = seam.JobWaiterTransferred, command.CommandID, seam.NewOpaqueID()
	waiter.TransferredAt, waiter.Revision = now(), waiter.Revision+1
	action.Receipt.ReceiptID = waiter.TransferReceiptID
	if err = s.addAction(job.JobTarget, action); err != nil {
		return seam.JobDetachAdmission{}, err
	}
	b.Waiter = &waiter
	if err = s.save(b); err != nil {
		s.actions[job.JobTarget] = s.actions[job.JobTarget][:len(s.actions[job.JobTarget])-1]
		return seam.JobDetachAdmission{}, err
	}
	s.log.Info("foreground waiter transferred", "job_id", job.JobID, "job_attempt_id", job.JobAttemptID, "waiter_id", waiter.WaiterID, "command_id", command.CommandID)
	return seam.JobDetachAdmission{Job: job, Waiter: waiter, Action: action}, nil
}

func validateDetach(command seam.JobDetachCommand) error {
	if err := validateWaiterIdentity(command.Target.JobWaiterIdentity); err != nil {
		return err
	}
	if command.CommandID == "" || command.Actor.Endpoint.PrincipalID == "" || command.Actor.Endpoint.HostID == "" {
		return jobErr(seam.CodeJobInvalid, "detach command identity is incomplete")
	}
	return nil
}

func newDetachAction(command seam.JobDetachCommand, job seam.JobRecord, state seam.JobActionState, reason string) seam.JobAction {
	created := now()
	return seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: job.JobTarget, Action: detachAction, Waiter: &command.Target, CommandID: command.CommandID, ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), Actor: command.Actor, ExpectedRevision: command.Target.Revision, AdmittedRevision: job.ControlRevision, CreatedAt: created}, State: state, ReasonCode: reason, UpdatedAt: created}
}
