package jobs

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// admitLocked checks the declared bounds and writes the accepted job file.
// The caller holds mu.
func (s *Store) admitLocked(intent seam.JobStartIntent, waiter *seam.JobWaiter) (seam.JobRecord, error) {
	names, err := s.files.List(jobfiles.Folder, ".json")
	if err != nil {
		return seam.JobRecord{}, storeErr("count retained jobs", err)
	}
	if len(names) >= seam.JobMaxRecords {
		s.log.Warn("job admission refused", "decision", "retained_capacity", "retained", len(names), "bound", seam.JobMaxRecords)
		return seam.JobRecord{}, jobErr(seam.CodeJobCapacity, "retained command-job capacity is full")
	}
	if len(s.active) >= seam.JobMaxActive {
		s.log.Warn("job admission refused", "decision", "active_capacity", "active", len(s.active), "bound", seam.JobMaxActive)
		return seam.JobRecord{}, jobErr(seam.CodeJobCapacity, "active command-job capacity is full")
	}
	created := now()
	record := seam.JobRecord{
		JobTarget:      seam.JobTarget{JobID: seam.NewOpaqueID(), JobAttemptID: seam.NewOpaqueID()},
		JobStartIntent: intent, ReceiptID: seam.NewOpaqueID(), State: seam.JobAccepted,
		CreatedAt: created, UpdatedAt: created,
	}
	b := body{Record: record}
	if waiter != nil {
		waiter.JobWaiterTarget = seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: record.JobTarget, WaiterID: seam.NewOpaqueID()}, Revision: 1}
		waiter.State, waiter.CreatedAt = seam.JobWaiterAttached, created
		b.Waiter = waiter
	}
	if err := s.save(b); err != nil {
		return seam.JobRecord{}, err
	}
	s.active[record.JobTarget] = struct{}{}
	return record, nil
}

func (s *Store) Admit(_ context.Context, intent seam.JobStartIntent) (seam.JobAdmission, error) {
	if err := validateIntent(intent); err != nil {
		return seam.JobAdmission{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.admitLocked(intent, nil)
	if err != nil {
		return seam.JobAdmission{}, err
	}
	s.logState(record, "admitted")
	return seam.JobAdmission{Job: record}, nil
}

func (s *Store) BeginLaunch(_ context.Context, target seam.JobTarget, owner seam.HostProcessIdentity) (seam.JobRecord, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobRecord{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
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
	if err = s.save(b); err != nil {
		return seam.JobRecord{}, err
	}
	s.logState(b.Record, "launch-claimed")
	return b.Record, nil
}

func (s *Store) MarkRunning(_ context.Context, target seam.JobTarget, owner, process seam.HostProcessIdentity) (seam.JobRecord, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobRecord{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.load(target)
	if err != nil {
		return seam.JobRecord{}, err
	}
	record := b.Record
	if !sameOwner(record.Owner, owner) {
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "job running owner does not match admission owner")
	}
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
	if err = s.save(b); err != nil {
		return seam.JobRecord{}, err
	}
	s.logState(b.Record, "running")
	return b.Record, nil
}
