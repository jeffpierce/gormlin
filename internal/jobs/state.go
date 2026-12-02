package jobs

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) Get(_ context.Context, target seam.JobTarget) (seam.JobRecord, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobRecord{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.loadRetained(target)
	return b.Record, err
}

// Lookup reads one command job by its job id alone, for a caller that holds
// only the id an agent saw (a goal tag); the record names its attempt. A job
// file of another kind is missing here.
func (s *Store) Lookup(_ context.Context, id seam.OpaqueID) (seam.JobRecord, error) {
	if id == "" {
		return seam.JobRecord{}, jobErr(seam.CodeJobInvalid, "job id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.loadRetained(seam.JobTarget{JobID: id})
	return b.Record, err
}

// Settle writes the terminal evidence. A job that is already terminal keeps
// its first evidence. A detached foreground job's parent is told through the
// in-process result outbox once the file is written. Every call ends in one
// terminal job event (terminal_event.go), written after the file write.
func (s *Store) Settle(ctx context.Context, target seam.JobTarget, owner seam.HostProcessIdentity, settlement seam.JobSettlement) (settled seam.JobRecord, err error) {
	var b body
	var finish func()
	var wait time.Duration
	if err = validateTarget(target); err == nil {
		if !validOutcome(settlement.Outcome) || settlement.ReasonCode == "" {
			err = jobErr(seam.CodeJobInvalid, "job settlement evidence is incomplete")
		} else {
			b, finish, wait, err = s.lockedLoad(ctx, target)
		}
	}
	unit := s.startTerminalUnit(ctx, unitJobSettle, target, b.Record.Producer.OperationID)
	defer unit.End(&err)
	unit.AddStage("lock_wait", wait)
	unit.Set("offered_outcome", string(settlement.Outcome))
	unit.Set("offered_reason", settlement.ReasonCode)
	wrote := false
	defer func() { endTerminalFailure(unit, err, wrote) }()
	if err != nil {
		return seam.JobRecord{}, err
	}
	defer s.unlockMutation(finish)
	record := b.Record
	if !sameOwner(record.Owner, owner) {
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "job settlement owner does not match admission owner")
	}
	if record.State == seam.JobTerminal {
		recordTerminal(unit, record, jobfiles.WriteReport{})
		unit.Set("decision", "already_terminal")
		unit.SetOutcome(seam.UnitOutcomeNoop)
		unit.SetEffect(seam.EffectNone)
		return record, nil
	}
	if err := validateSettlement(record, settlement); err != nil {
		return seam.JobRecord{}, err
	}
	b.Record.State, b.Record.Outcome, b.Record.Exit = seam.JobTerminal, settlement.Outcome, cloneExit(settlement.Exit)
	b.Record.ReasonCode, b.Record.UpdatedAt = settlement.ReasonCode, now()
	unconfirmed := record.ExternalOutcomeUnconfirmed || settlement.ExternalOutcomeUnconfirmed
	b.Record.Cause = settlement.Cause
	if unconfirmed {
		// The job ended; only the container's own completion could not be confirmed.
		// Say so on the record instead of leaving the job unsettled.
		b.Record.Cause = unconfirmedCompletionCause(settlement.Cause)
	}
	b.Record.ControlRevision++
	result := settleWaiter(&b)
	var report jobfiles.WriteReport
	wrote = true
	if err = s.saveTerminal(b, &report); err != nil {
		return seam.JobRecord{}, err
	}
	delete(s.active, target)
	if result != nil {
		s.insertResult(*result, b.Record.UpdatedAt)
	}
	recordTerminal(unit, b.Record, report)
	// The record keeps only the flag it was admitted with; this settlement's
	// own uncertainty (restart recovery infers it, jobcontrol/recovery.go) is
	// said in its cause. The event carries the effective value it acted on.
	unit.Set("external_outcome_unconfirmed", unconfirmed)
	unit.SetEffect(seam.EffectCommitted)
	if unconfirmed {
		// The settlement completed; a leftover container may still be running,
		// which an operator checks (WARN, Recent problems).
		unit.MarkOperatorActionable()
	}
	return b.Record, nil
}

// unconfirmedCompletionCause is the plain-words cause recorded when a job is settled
// while its container's completion is not confirmed.
func unconfirmedCompletionCause(cause string) string {
	const note = "The job ended, but its container's completion was not confirmed; a leftover container may still be running."
	if cause == "" {
		return note
	}
	return note + " " + cause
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
	// Empty optional lists are omitted on disk and read back as nil. Give
	// the in-memory outbox snapshot the same form before revalidation.
	copy.EscapedSeen = append([]string(nil), exit.EscapedSeen...)
	copy.EscapedKilled = append([]string(nil), exit.EscapedKilled...)
	copy.EscapedSurvived = append([]string(nil), exit.EscapedSurvived...)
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
	if !sameOwner(b.Record.Owner, owner) {
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "job shutdown owner does not match admission owner")
	}
	if b.Record.State == seam.JobTerminal {
		return b.Record, nil
	}
	if !b.Record.ShutdownRequested {
		b.Record.ShutdownRequested, b.Record.UpdatedAt = true, now()
		b.Record.ControlRevision++
		if err = s.saveMutation(b); err != nil {
			return seam.JobRecord{}, err
		}
	}
	s.logState(b.Record, "shutdown-requested")
	return b.Record, nil
}
