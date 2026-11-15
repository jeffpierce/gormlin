package jobs

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.JobCleanupRecorder = (*Store)(nil)

// RecordCleanup mutates the current job under the repository lock, preserving
// concurrent cancellation/waiter/output updates. The existing job is the only
// durable home for the exact process and observed exit while cleanup is held.
func (s *Store) RecordCleanup(ctx context.Context, target seam.JobTarget, owner seam.HostProcessIdentity, root *seam.HostProcessIdentity, evidence seam.JobSettlement) (seam.JobRecord, error) {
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
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "job cleanup owner does not match admission owner")
	}
	if b.Record.State == seam.JobTerminal {
		return b.Record, nil
	}
	previous := b.Record
	b.Record.ExternalOutcomeUnconfirmed = b.Record.ExternalOutcomeUnconfirmed || evidence.ExternalOutcomeUnconfirmed
	if root != nil {
		if root.MachineID == "" || root.PID <= 0 || root.CreationToken == "" || (b.Record.Process != nil && !sameOwner(*b.Record.Process, *root)) {
			return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "job cleanup process identity conflicts with retained identity")
		}
		copyRoot := *root
		b.Record.Process = &copyRoot
	}
	if evidence.NoProcessCreated && (b.Record.Process != nil || evidence.Exit != nil) {
		return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "job cleanup no-process evidence conflicts with process evidence")
	}
	if evidence.Exit != nil && (b.Record.Exit == nil || !b.Record.Exit.RootExited || !b.Record.Exit.GroupEmpty) {
		next := cloneExit(evidence.Exit)
		if prior := b.Record.Exit; prior != nil {
			next.RootExited = next.RootExited || prior.RootExited
			next.GroupEmpty = next.GroupEmpty || prior.GroupEmpty
			next.OutputDrainComplete = prior.OutputDrainComplete
			if prior.RootExitCode != nil {
				code := *prior.RootExitCode
				next.RootExitCode = &code
			}
		}
		b.Record.Exit = next
	}
	if evidence.Cause != "" {
		b.Record.Cause = evidence.Cause
	}
	b.Record.ReasonCode = "launch_cleanup_pending"
	if evidence.NoProcessCreated {
		b.Record.ReasonCode = "launch_cleanup_pending_no_process"
	}
	if previous.ExternalOutcomeUnconfirmed == b.Record.ExternalOutcomeUnconfirmed && previous.Cause == b.Record.Cause && previous.ReasonCode == b.Record.ReasonCode && reflect.DeepEqual(previous.Process, b.Record.Process) && reflect.DeepEqual(previous.Exit, b.Record.Exit) {
		return b.Record, nil
	}
	b.Record.UpdatedAt = now()
	b.Record.ControlRevision++
	if err := s.saveMutation(b); err != nil {
		return seam.JobRecord{}, err
	}
	s.logState(b.Record, "cleanup-evidence-retained")
	return b.Record, nil
}
