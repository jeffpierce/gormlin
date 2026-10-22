package jobs

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) Get(ctx context.Context, target seam.JobTarget) (seam.JobRecord, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobRecord{}, err
	}
	tx, err := s.read(ctx)
	if err != nil {
		return seam.JobRecord{}, safeDBError("begin job read", err)
	}
	defer tx.Close()
	return loadJob(ctx, tx, target)
}

func (s *Store) Settle(ctx context.Context, target seam.JobTarget, owner seam.HostProcessIdentity, settlement seam.JobSettlement) (seam.JobRecord, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobRecord{}, err
	}
	if !validOutcome(settlement.Outcome) || settlement.ReasonCode == "" {
		return seam.JobRecord{}, jobErr(seam.CodeJobInvalid, "job settlement evidence is incomplete")
	}
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobRecord{}, safeDBError("begin settlement transaction", err)
	}
	defer tx.Rollback()
	record, err := loadJob(ctx, tx, target)
	if err != nil {
		return seam.JobRecord{}, err
	}
	if !sameOwner(record.Owner, owner) {
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "job settlement owner does not match admission owner")
	}
	evidence, err := encode(settlement)
	if err != nil {
		return seam.JobRecord{}, safeDBError("encode settlement evidence", err)
	}
	if record.State == seam.JobTerminal {
		var prior string
		if err = tx.QueryRow(ctx, `SELECT terminal_evidence_json FROM command_jobs WHERE job_id=? AND job_attempt_id=?`, target.JobID, target.JobAttemptID).Scan(&prior); err != nil {
			return seam.JobRecord{}, safeDBError("read terminal evidence", err)
		}
		if prior != evidence {
			return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "terminal job evidence is immutable")
		}
		_ = tx.Rollback()
		return record, nil
	}
	if err := validateSettlement(record, settlement); err != nil {
		return seam.JobRecord{}, err
	}
	record.State, record.Outcome, record.Exit = seam.JobTerminal, settlement.Outcome, cloneExit(settlement.Exit)
	record.ReasonCode, record.UpdatedAt = settlement.ReasonCode, now()
	record.ControlRevision++
	if err = putJob(ctx, tx, record); err != nil {
		return seam.JobRecord{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE command_jobs SET terminal_evidence_json=? WHERE job_id=? AND job_attempt_id=?`, evidence, target.JobID, target.JobAttemptID); err != nil {
		return seam.JobRecord{}, safeDBError("persist terminal evidence", err)
	}
	if err = finalizeSettlementActions(ctx, tx, record); err != nil {
		return seam.JobRecord{}, err
	}
	if err = settleForeground(ctx, tx, record); err != nil {
		return seam.JobRecord{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.JobRecord{}, safeDBError("commit settlement", err)
	}
	s.logState(record, "settled")
	return record, nil
}

func validateSettlement(record seam.JobRecord, settlement seam.JobSettlement) error {
	if settlement.NoProcessCreated && (record.Process != nil || settlement.Exit != nil) {
		return jobErr(seam.CodeJobInvalid, "no-process evidence conflicts with process or exit evidence")
	}
	if settlement.Outcome == seam.JobSucceeded {
		if record.Process == nil || settlement.Exit == nil || !settlement.Exit.RootExited || settlement.Exit.RootExitCode == nil || *settlement.Exit.RootExitCode != 0 || !settlement.Exit.GroupEmpty || record.CancelRequested || record.ShutdownRequested {
			return jobErr(seam.CodeJobInvalid, "successful settlement lacks qualified root and group evidence")
		}
	}
	if settlement.Outcome == seam.JobFailed {
		if settlement.NoProcessCreated {
			if record.Process != nil || settlement.Exit != nil || (record.State != seam.JobAccepted && record.State != seam.JobStarting) {
				return jobErr(seam.CodeJobInvalid, "failed no-process evidence is inconsistent")
			}
		} else if settlement.Exit == nil || !settlement.Exit.RootExited || !settlement.Exit.GroupEmpty || settlement.Exit.RootExitCode == nil || *settlement.Exit.RootExitCode == 0 {
			return jobErr(seam.CodeJobInvalid, "failed settlement lacks qualified root and group evidence")
		}
	}
	if settlement.Outcome == seam.JobCancelled {
		if record.Process == nil {
			if !settlement.NoProcessCreated || (record.State != seam.JobAccepted && record.State != seam.JobStarting) || !record.CancelRequested {
				return jobErr(seam.CodeJobInvalid, "cancelled no-process settlement is not an admitted cancel")
			}
		} else if (!record.CancelRequested && !record.ShutdownRequested) || settlement.Exit == nil || !settlement.Exit.RootExited || !settlement.Exit.GroupEmpty {
			return jobErr(seam.CodeJobInvalid, "cancelled settlement lacks intent or qualified group exit")
		}
	}
	return nil
}

func cloneExit(exit *seam.JobProcessExit) *seam.JobProcessExit {
	if exit == nil {
		return nil
	}
	copy := *exit
	if exit.RootExitCode != nil {
		code := *exit.RootExitCode
		copy.RootExitCode = &code
	}
	return &copy
}

func (s *Store) MarkShutdown(ctx context.Context, target seam.JobTarget, owner seam.HostProcessIdentity) (seam.JobRecord, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobRecord{}, err
	}
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobRecord{}, safeDBError("begin shutdown transaction", err)
	}
	defer tx.Rollback()
	record, err := loadJob(ctx, tx, target)
	if err != nil {
		return seam.JobRecord{}, err
	}
	if !sameOwner(record.Owner, owner) {
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "job shutdown owner does not match admission owner")
	}
	if record.State == seam.JobTerminal {
		return record, nil
	}
	if !record.ShutdownRequested {
		record.ShutdownRequested, record.UpdatedAt = true, now()
		record.ControlRevision++
		if err = putJob(ctx, tx, record); err != nil {
			return seam.JobRecord{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return seam.JobRecord{}, safeDBError("commit shutdown intent", err)
	}
	s.logState(record, "shutdown-requested")
	return record, nil
}
