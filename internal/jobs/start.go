package jobs

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// admitLocked writes the accepted job file. A waiter arrives attached
// (foreground) or transferred (background); a transferred one is transferred
// as of admission. The caller holds mu.
func (s *Store) admitLocked(intent seam.JobStartIntent, waiter *seam.JobWaiter, target seam.JobTarget) (seam.JobRecord, error) {
	created := now()
	record := seam.JobRecord{
		JobTarget:      target,
		JobStartIntent: intent, ReceiptID: seam.NewOpaqueID(), State: seam.JobAccepted,
		CreatedAt: created, UpdatedAt: created,
	}
	b := body{Record: record}
	if waiter != nil {
		waiter.JobWaiterTarget = seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: record.JobTarget, WaiterID: seam.NewOpaqueID()}, Revision: 1}
		waiter.CreatedAt = created
		if waiter.State == seam.JobWaiterTransferred {
			waiter.TransferredAt = created
		}
		b.Waiter = waiter
	}
	if err := s.saveNew(b); err != nil {
		return seam.JobRecord{}, err
	}
	s.active[record.JobTarget] = struct{}{}
	if up := record.Producer.Upstream; up != nil && up.RunID != "" {
		s.log.Debug("command job stamped with its DAG run", "job_id", record.JobID, "run_id", up.RunID, "task_id", up.TaskID,
			"attempt_id", up.AttemptID, "effect", "the run's Jobs view and evidence list this command's output")
	}
	return record, nil
}

func (s *Store) Admit(ctx context.Context, intent seam.JobStartIntent) (seam.JobAdmission, error) {
	if err := validateIntent(intent); err != nil {
		return seam.JobAdmission{}, err
	}
	target := seam.JobTarget{JobID: seam.NewOpaqueID(), JobAttemptID: seam.NewOpaqueID()}
	finish, err := s.beginMutation(ctx, target.JobID)
	if err != nil {
		return seam.JobAdmission{}, err
	}
	s.mu.Lock()
	defer s.unlockMutation(finish)
	record, err := s.admitLocked(intent, nil, target)
	if err != nil {
		return seam.JobAdmission{}, err
	}
	return seam.JobAdmission{Job: record}, nil
}

func (s *Store) BeginLaunch(ctx context.Context, target seam.JobTarget, owner seam.HostProcessIdentity) (seam.JobRecord, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobRecord{}, err
	}
	finish, err := s.beginMutation(ctx, target.JobID)
	if err != nil {
		return seam.JobRecord{}, err
	}
	s.mu.Lock()
	defer s.unlockMutation(finish)
	b, err := s.load(target)
	if err != nil {
		return seam.JobRecord{}, err
	}
	record := b.Record
	if !sameOwner(record.Owner, owner) {
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "job launch owner does not match admission owner")
	}
	if record.State != seam.JobAccepted {
		return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "job launch was already claimed or settled")
	}
	if record.CancelRequested || record.ShutdownRequested {
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "job launch was cancelled before process creation")
	}
	b.Record.State, b.Record.UpdatedAt = seam.JobStarting, now()
	b.Record.ControlRevision++
	if err = s.saveMutation(b); err != nil {
		return seam.JobRecord{}, err
	}
	return b.Record, nil
}

func (s *Store) MarkRunning(ctx context.Context, target seam.JobTarget, owner, process seam.HostProcessIdentity) (seam.JobRecord, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobRecord{}, err
	}
	finish, err := s.beginMutation(ctx, target.JobID)
	if err != nil {
		return seam.JobRecord{}, err
	}
	s.mu.Lock()
	defer s.unlockMutation(finish)
	b, err := s.load(target)
	if err != nil {
		return seam.JobRecord{}, err
	}
	record := b.Record
	if record.State == seam.JobTerminal {
		return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "job is already terminal")
	}
	if record.State != seam.JobStarting && record.State != seam.JobRunning {
		return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "job is not launchable")
	}
	if record.Process != nil {
		if !sameOwner(*record.Process, process) {
			return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "job process incarnation changed")
		}
		return record, nil
	}
	b.Record.Process = &process
	b.Record.State, b.Record.UpdatedAt = seam.JobRunning, now()
	b.Record.ControlRevision++
	if err = s.saveMutation(b); err != nil {
		return seam.JobRecord{}, err
	}
	return b.Record, nil
}
