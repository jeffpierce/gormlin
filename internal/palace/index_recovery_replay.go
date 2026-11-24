package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReplayRecordedIndexCommand checks the selected saved record and reads its
// current run under the same Store lock. A missing record never enters StartIndex
// or ControlIndex and therefore cannot become a new effect after restore. The
// record is found by the run's own identity and the saved request, never by
// reusing a caller's command_id, so it works for a command any caller sent.
func (s *IndexService) ReplayRecordedIndexCommand(ctx context.Context, in seam.PalaceIndexRecordedReplay) (seam.PalaceIndexRun, error) {
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if err := validateIndexRecoveryTarget(in.Database, in.RunID); err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if in.Record.RunID != in.RunID || (in.Record.Start == nil) == (in.Record.Control == nil) {
		return seam.PalaceIndexRun{}, indexRecoveryInvalid("Select one exact saved index command.")
	}
	if s == nil || s.store == nil {
		return seam.PalaceIndexRun{}, indexRecoveryUnavailable("store_unavailable")
	}
	s.store.mu.Lock()
	engine, err := s.store.readExistingEngineLocked(in.Database)
	if err != nil {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, indexRecoveryUnavailable("snapshot_unavailable")
	}
	run, ok := engine.IndexRuns[in.RunID]
	if !ok || run.RunID != in.RunID || run.Database != in.Database {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, indexRecoveryUnavailable("run_not_found")
	}
	var cancelAttempt int
	if start := in.Record.Start; start != nil {
		if in.Record.AppliedAttempt != 0 || start.Database != in.Database || validIndexStart(*start) != nil {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, indexRecoveryInvalid("The selected saved start is invalid.")
		}
		if run.CommandID == "" || run.CommandID != start.CommandID || run.Archive != string(start.Archive) || run.Mode != string(start.Mode) {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, indexRecoveryMissing()
		}
	} else {
		control := *in.Record.Control
		if control.Database != in.Database || control.RunID != in.RunID || validIndexControl(control) != nil || in.Record.AppliedAttempt < 1 {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, indexRecoveryInvalid("The selected saved control is invalid.")
		}
		found, e := recordedIndexControlLocked(ctx, engine, control, in.Record.AppliedAttempt)
		if e != nil {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, e
		}
		if !found {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, indexRecoveryMissing()
		}
		if control.Action == "stop" && run.State == indexStateStopping && run.Attempt == in.Record.AppliedAttempt {
			cancelAttempt = in.Record.AppliedAttempt
		}
	}
	if err := memoryContext(ctx); err != nil {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, err
	}
	if run.State == indexStateInterrupted {
		if failure := s.runtimeFailure(in.Database, in.RunID); failure != "" {
			run.LastError = failure
		}
	}
	observed := indexRunWire(run)
	s.store.mu.Unlock()
	cancelDisposition := "not_applicable"
	commandID, action := "", "start"
	args := []any{}
	if in.Record.Start != nil {
		commandID = in.Record.Start.CommandID
	} else {
		commandID, action = in.Record.Control.CommandID, string(in.Record.Control.Action)
		cancelDisposition = "not_needed"
		args = append(args, "observed_attempt", in.Record.Control.ExpectedAttempt, "applied_attempt", in.Record.AppliedAttempt)
	}
	if cancelAttempt != 0 {
		cancelDisposition = "no_matching_owner"
		if s.cancelRun(in.Database, in.RunID, cancelAttempt) {
			// The cancel function was called; worker settlement is a separate observation.
			cancelDisposition = "requested"
		}
	}
	args = append(args, "operation", "index_recovery_replay", "command_id", coverageLogIdentifier(commandID),
		"request_action", action, "database", coverageLogIdentifier(in.Database), "run_id", coverageLogIdentifier(in.RunID),
		"current_attempt", run.Attempt, "observed_state", coverageLogIdentifier(run.State),
		"outcome", "replayed_observation", "cancel_disposition", cancelDisposition)
	s.store.semanticDiagnostic("info", "palace index maintenance", args...)
	return observed, nil
}

// recordedIndexControlLocked reports whether this exact saved control exists for
// the run, whichever caller sent it. The store lock is held.
func recordedIndexControlLocked(ctx context.Context, engine *snapshotData, control seam.PalaceIndexControl, applied int) (bool, error) {
	for key, saved := range engine.IndexControlReplay {
		if err := memoryContext(ctx); err != nil {
			return false, err
		}
		if saved.Database == control.Database && saved.RunID == control.RunID && saved.Action == string(control.Action) &&
			saved.ExpectedAttempt == control.ExpectedAttempt && saved.AppliedAttempt == applied && indexControlCommandID(key, saved) == control.CommandID {
			return true, nil
		}
	}
	return false, nil
}

func indexRecoveryMissing() error {
	return indexError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryAfterUserAction, "The selected saved command is missing or changed. Reload the list and inspect current status.", "index_recovery_record_changed")
}

var _ seam.PalaceIndexRecoveryService = (*IndexService)(nil)
