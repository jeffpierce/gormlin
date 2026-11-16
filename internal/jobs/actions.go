package jobs

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Endpoint incarnation is provenance, not part of action replay semantics.
func sameActionActor(a, b seam.JobControlActor) bool {
	return a.Endpoint.PrincipalID == b.Endpoint.PrincipalID && a.Endpoint.HostID == b.Endpoint.HostID && a.OperationID == b.OperationID && a.ToolCallID == b.ToolCallID
}

func (s *Store) AdmitCancel(ctx context.Context, command seam.JobCancelCommand) (seam.JobCancelAdmission, error) {
	ctx, flush := actionNoticeContext(ctx)
	defer flush()
	if err := validateCancel(command); err != nil {
		return seam.JobCancelAdmission{}, err
	}
	release, global, err := s.acquireGlobalActionKeyForControl(ctx, command.JobTarget, command.Actor.Endpoint.PrincipalID, command.CommandID)
	if err != nil {
		return seam.JobCancelAdmission{}, err
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	finish, err := s.beginMutation(ctx, command.JobID)
	if err != nil {
		return seam.JobCancelAdmission{}, err
	}
	defer s.unlockMutation(func() {
		finish()
		release()
		release = nil
	})
	b, prior, exists, committed, err := s.lockActionLookup(ctx, command.JobTarget, command.CommandID, false)
	if err != nil {
		return seam.JobCancelAdmission{}, err
	}
	job := b.Record
	if (job.Producer.PrincipalID != "" && job.Producer.PrincipalID != command.Actor.Endpoint.PrincipalID) || (job.Producer.HostID != "" && job.Producer.HostID != command.Actor.Endpoint.HostID) {
		return seam.JobCancelAdmission{}, jobErr(seam.CodeJobDenied, "cancel actor does not match the job principal and host")
	}
	if exists {
		if (prior.Receipt.Action != "" && prior.Receipt.Action != "cancel") || prior.Receipt.Waiter != nil ||
			prior.Receipt.ExpectedRevision != command.ExpectedRevision || !sameActionActor(prior.Receipt.Actor, command.Actor) {
			return seam.JobCancelAdmission{}, jobErr(seam.CodeJobConflict, "cancel command identity was reused with different content")
		}
		if committed {
			prior = s.observeActionReplay(job.JobTarget, prior, global)
			return seam.JobCancelAdmission{Job: job, Action: prior, Replayed: true}, nil
		}
	}
	if global == globalIdentityConflict {
		return seam.JobCancelAdmission{}, jobErr(seam.CodeJobConflict, "action command identity already belongs to a different job")
	}
	uncertainties, err := s.actionIdentityUncertainties(job.JobTarget, global)
	if err != nil {
		return seam.JobCancelAdmission{}, err
	}
	admittedRevision := job.ControlRevision
	if job.State != seam.JobTerminal && !job.CancelRequested {
		b.Record.CancelRequested, b.Record.UpdatedAt = true, now()
		b.Record.ControlRevision++
		admittedRevision = b.Record.ControlRevision
	}
	state := seam.JobActionAdmitted
	if job.State == seam.JobTerminal {
		state = seam.JobActionCompleted
	}
	created := now()
	action := seam.JobAction{Receipt: seam.JobActionReceipt{
		JobTarget: job.JobTarget, CommandID: command.CommandID,
		ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(),
		TraceID: seam.NewOpaqueID(), Actor: command.Actor,
		ExpectedRevision: command.ExpectedRevision, AdmittedRevision: admittedRevision, CreatedAt: created,
		ReplayIdentityUncertainties: uncertainties,
	}, State: state, UpdatedAt: created}
	if state == seam.JobActionCompleted {
		action.ReasonCode = "terminal_before_cancel"
	}
	if err = s.commitAction(ctx, &b, action); err != nil {
		return seam.JobCancelAdmission{}, err
	}
	// A cancel is never refused: it stops a moved job, and finds a job that
	// is already stopping or ended unchanged. The receipt names what was first.
	if first := decidedFirst(job, b.Waiter); first != "" {
		effect := "the job was already stopping or ended; nothing changed"
		if !job.CancelRequested && job.State != seam.JobTerminal {
			effect = "the job was moved to the background; this cancel stops it"
		}
		s.afterMutation(func() {
			s.log.Info("job cancel found an earlier decision", "receipt", true, "job_id", job.JobID, "command_id", command.CommandID,
				"decision", first, "effect", effect)
		})
	}
	s.logState(b.Record, "cancel-admitted")
	return seam.JobCancelAdmission{Job: b.Record, Action: action}, nil
}

func (s *Store) SetAction(ctx context.Context, target seam.JobTarget, commandID seam.OpaqueID, owner seam.HostProcessIdentity, state seam.JobActionState, reason string) (seam.JobAction, error) {
	ctx, flush := actionNoticeContext(ctx)
	defer flush()
	if err := validateTarget(target); err != nil {
		return seam.JobAction{}, err
	}
	if commandID == "" || !validActionState(state) {
		return seam.JobAction{}, jobErr(seam.CodeJobInvalid, "job action identity or state is invalid")
	}
	finish, err := s.beginMutation(ctx, target.JobID)
	if err != nil {
		return seam.JobAction{}, err
	}
	defer s.unlockMutation(finish)
	b, action, _, committed, err := s.lockActionLookup(ctx, target, commandID, false)
	if err != nil {
		return seam.JobAction{}, err
	}
	if !sameOwner(b.Record.Owner, owner) {
		return seam.JobAction{}, jobErr(seam.CodeJobDenied, "job action owner does not match admission owner")
	}
	if !committed {
		return seam.JobAction{}, jobErr(seam.CodeJobMissing, "job action was not found")
	}
	if !actionTransition(action.State, state) {
		return seam.JobAction{}, jobErr(seam.CodeJobConflict, "job action state transition is not allowed")
	}
	if action.State == state && action.ReasonCode == reason {
		return action, nil
	}
	if action.ProgressObservation == seam.JobProgressPriorUnknown {
		return seam.JobAction{}, jobErr(seam.CodeJobConflict, "action progress is unavailable; its prior state cannot be safely changed")
	}
	if actionFinal(action.State) {
		return seam.JobAction{}, jobErr(seam.CodeJobConflict, "completed job action progress is immutable")
	}
	action.State, action.ReasonCode, action.UpdatedAt = state, reason, now()
	// A failed sidecar write may still have changed the journal or index.
	s.afterMutation(func() { s.jobs.SidecarChanged(Kind) })
	if err = s.appendAction(target, "progress", action); err != nil {
		return seam.JobAction{}, err
	}
	s.afterMutation(func() {
		s.log.Info("job action progress", "job_id", target.JobID, "job_attempt_id", target.JobAttemptID,
			"command_id", commandID, "state", state, "reason", reason)
	})
	return action, nil
}
