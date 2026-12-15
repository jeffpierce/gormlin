package jobs

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Endpoint incarnation is provenance, not part of action replay semantics.
func sameActionActor(a, b seam.JobControlActor) bool {
	return a.Endpoint.PrincipalID == b.Endpoint.PrincipalID && a.Endpoint.HostID == b.Endpoint.HostID && a.OperationID == b.OperationID && a.ToolCallID == b.ToolCallID
}

// AdmitCancel records a stop. The replay lookup reads only the target job's own
// action journal: a command id is minted per call, so it cannot belong to
// another job and no other job's files are read. A repeat is a success whose
// Disposition names what it found.
func (s *Store) AdmitCancel(ctx context.Context, command seam.JobCancelCommand) (seam.JobCancelAdmission, error) {
	arrived := time.Now()
	ctx, flush := actionNoticeContext(ctx)
	defer flush()
	if err := validateCancel(command); err != nil {
		return seam.JobCancelAdmission{}, err
	}
	finish, err := s.beginMutation(ctx, command.JobID)
	if err != nil {
		return seam.JobCancelAdmission{}, err
	}
	waited := time.Since(arrived)
	defer s.unlockMutation(finish)
	looked := time.Now()
	b, prior, exists, committed, err := s.lockActionLookup(ctx, command.JobTarget, command.CommandID, activeAction)
	if err != nil {
		return seam.JobCancelAdmission{}, err
	}
	lookupMS := time.Since(looked).Milliseconds()
	job := b.Record
	if job.Producer.PrincipalID != "" && job.Producer.PrincipalID != command.Actor.Endpoint.PrincipalID {
		return seam.JobCancelAdmission{}, jobErr(seam.CodeJobDenied, "cancel actor is not the job's principal")
	}
	disposition := seam.JobCancelStopping
	switch {
	case job.State == seam.JobTerminal:
		disposition = seam.JobCancelAlreadyEnded
	case job.CancelRequested:
		disposition = seam.JobCancelAlreadyStopping
	}
	if exists {
		if (prior.Receipt.Action != "" && prior.Receipt.Action != "cancel") || prior.Receipt.Waiter != nil {
			return seam.JobCancelAdmission{}, jobErr(seam.CodeJobConflict, "command identity already records a different kind of action")
		}
		if committed {
			prior = s.observeActionReplay(job.JobTarget, prior)
			return seam.JobCancelAdmission{Job: job, Action: prior, Disposition: disposition, Replayed: true}, nil
		}
	}
	uncertainties, err := s.actionIdentityUncertainties(job.JobTarget)
	if err != nil {
		return seam.JobCancelAdmission{}, err
	}
	if command.LiveStopIndexFull && job.State != seam.JobTerminal && len(uncertainties) != 0 {
		return seam.JobCancelAdmission{}, jobErr(seam.CodeJobConflict, "Stop was not sent because the job history cannot distinguish this command from a replay")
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
		AdmittedRevision: admittedRevision, CreatedAt: created,
		ReplayIdentityUncertainties: uncertainties,
	}, State: state, UpdatedAt: created}
	if state == seam.JobActionCompleted {
		action.ReasonCode = "terminal_before_cancel"
	}
	wrote := time.Now()
	if err = s.commitAction(ctx, &b, action); err != nil {
		return seam.JobCancelAdmission{}, err
	}
	recordMS := time.Since(wrote).Milliseconds()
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
	s.afterMutation(func() {
		s.log.Info("job cancel recorded", "receipt", true, "job_id", job.JobID, "job_attempt_id", job.JobAttemptID,
			"command_id", command.CommandID, "disposition", disposition, "wait_ms", waited.Milliseconds(), "lookup_ms", lookupMS, "record_ms", recordMS)
	})
	s.logState(b.Record, "cancel-admitted")
	return seam.JobCancelAdmission{Job: b.Record, Action: action, Disposition: disposition}, nil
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
	b, action, _, committed, err := s.lockActionLookup(ctx, target, commandID, activeAction)
	if err != nil {
		return seam.JobAction{}, err
	}
	if !sameOwner(b.Record.Owner, owner) {
		return seam.JobAction{}, jobErr(seam.CodeJobDenied, "job action owner does not match admission owner")
	}
	if !committed {
		return seam.JobAction{}, jobErr(seam.CodeJobMissing, "job action was not found")
	}
	if action.State == state && action.ReasonCode == reason {
		return action, nil
	}
	// Progress is recorded after the effect it describes. When the action has
	// already reached a state this report cannot move on from (a final
	// observation won), the earlier record stands: that is a success that
	// changes nothing, not an error for the control that already took effect.
	if !actionTransition(action.State, state) || (actionFinal(action.State) && action.ProgressObservation != seam.JobProgressPriorUnknown) {
		from := action.State
		s.afterMutation(func() {
			s.log.Info("job action progress already settled", "module", "jobs", "receipt", true, "job_id", target.JobID, "job_attempt_id", target.JobAttemptID,
				"command_id", commandID, "recorded_state", from, "reported_state", state, "reason", reason, "effect", "the action already ended in its recorded state; nothing changed")
		})
		return action, nil
	}
	if action.ProgressObservation == seam.JobProgressPriorUnknown {
		return seam.JobAction{}, jobErr(seam.CodeJobConflict, "action progress is unavailable; its prior state cannot be safely changed")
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
