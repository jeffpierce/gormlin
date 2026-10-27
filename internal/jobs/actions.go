package jobs

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Control actions are in-process: they show an operator what was asked of a
// running job and end with Gormlin. The job file records only the intent
// (CancelRequested) and the outcome.

func isFence(a seam.JobAction) bool { return a.Receipt.Action == "" && a.Receipt.Waiter != nil }

// findAction returns the index of the action with commandID. The caller holds mu.
func (s *Store) findAction(target seam.JobTarget, commandID seam.OpaqueID) int {
	for i, a := range s.actions[target] {
		if a.Receipt.CommandID == commandID {
			return i
		}
	}
	return -1
}

// addAction appends a, refusing an external action beyond the per-job bound.
// Fence actions have their own two slots (one per fence reason). The caller holds mu.
func (s *Store) addAction(target seam.JobTarget, a seam.JobAction) error {
	if !isFence(a) {
		external := 0
		for _, prior := range s.actions[target] {
			if !isFence(prior) {
				external++
			}
		}
		if external >= seam.JobMaxActionsPerJob {
			s.log.Warn("job action refused", "job_id", target.JobID, "decision", "action_capacity", "bound", seam.JobMaxActionsPerJob)
			return jobErr(seam.CodeJobCapacity, "job action capacity is full")
		}
	}
	s.actions[target] = append(s.actions[target], a)
	return nil
}

func (s *Store) AdmitCancel(_ context.Context, command seam.JobCancelCommand) (seam.JobCancelAdmission, error) {
	if err := validateCancel(command); err != nil {
		return seam.JobCancelAdmission{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.load(command.JobTarget)
	if err != nil {
		return seam.JobCancelAdmission{}, err
	}
	job := b.Record
	if i := s.findAction(job.JobTarget, command.CommandID); i >= 0 {
		return seam.JobCancelAdmission{Job: job, Action: s.actions[job.JobTarget][i], Replayed: true}, nil
	}
	if job.Producer.PrincipalID != command.Actor.Endpoint.PrincipalID || job.Producer.HostID != command.Actor.Endpoint.HostID {
		return seam.JobCancelAdmission{}, jobErr(seam.CodeJobDenied, "cancel actor is not the job producer host")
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
	}, State: state, UpdatedAt: created}
	if state == seam.JobActionCompleted {
		action.ReasonCode = "terminal_before_cancel"
	}
	if err = s.addAction(job.JobTarget, action); err != nil {
		return seam.JobCancelAdmission{}, err
	}
	if job.State != seam.JobTerminal && b.Record.CancelRequested && !job.CancelRequested {
		if err = s.save(b); err != nil {
			s.actions[job.JobTarget] = s.actions[job.JobTarget][:len(s.actions[job.JobTarget])-1]
			return seam.JobCancelAdmission{}, err
		}
	}
	s.logState(b.Record, "cancel-admitted")
	return seam.JobCancelAdmission{Job: b.Record, Action: action}, nil
}

func (s *Store) SetAction(_ context.Context, target seam.JobTarget, commandID seam.OpaqueID, owner seam.HostProcessIdentity, state seam.JobActionState, reason string) (seam.JobAction, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobAction{}, err
	}
	if commandID == "" || !validActionState(state) {
		return seam.JobAction{}, jobErr(seam.CodeJobInvalid, "job action identity or state is invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.load(target)
	if err != nil {
		return seam.JobAction{}, err
	}
	if !sameOwner(b.Record.Owner, owner) {
		return seam.JobAction{}, jobErr(seam.CodeJobDenied, "job action owner does not match admission owner")
	}
	i := s.findAction(target, commandID)
	if i < 0 {
		return seam.JobAction{}, jobErr(seam.CodeJobMissing, "job action was not found")
	}
	action := s.actions[target][i]
	if !actionTransition(action.State, state) {
		return seam.JobAction{}, jobErr(seam.CodeJobConflict, "job action state transition is not allowed")
	}
	if action.State == state && action.ReasonCode == reason {
		return action, nil
	}
	if actionFinal(action.State) {
		return seam.JobAction{}, jobErr(seam.CodeJobConflict, "completed job action progress is immutable")
	}
	action.State, action.ReasonCode, action.UpdatedAt = state, reason, now()
	s.actions[target][i] = action
	s.log.Info("job action progress", "job_id", target.JobID, "job_attempt_id", target.JobAttemptID,
		"command_id", commandID, "state", state, "reason", reason)
	return action, nil
}

func (s *Store) Actions(_ context.Context, target seam.JobTarget) ([]seam.JobAction, error) {
	if err := validateTarget(target); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.load(target); err != nil {
		return nil, err
	}
	return append([]seam.JobAction{}, s.actions[target]...), nil
}
