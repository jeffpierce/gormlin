package palace

import (
	"context"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// indexControlRecord is a minimal exact request identity in the Palace snapshot.
// The response is the current observation of the saved run, not a stale result.
type indexControlRecord struct {
	Database, RunID, Action string
	ExpectedAttempt         int
	AppliedAttempt          int
}

func indexControlRecordFor(in seam.PalaceIndexControl) indexControlRecord {
	return indexControlRecord{Database: in.Database, RunID: in.RunID, Action: string(in.Action), ExpectedAttempt: in.ExpectedAttempt}
}

// The store lock is held. Old records cannot establish the observed attempt.
func lookupIndexControlLocked(engine *snapshotData, in seam.PalaceIndexControl) (bool, error) {
	for _, run := range engine.IndexRuns {
		if run.CommandID == in.CommandID {
			return false, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryNever, "This index command ID belongs to a start request.", "index_command_conflict")
		}
	}
	if err := checkLegacyIndexCommandLocked(engine, in.CommandID); err != nil {
		return false, err
	}
	if saved, ok := engine.IndexControlReplay[in.CommandID]; ok {
		if saved.Database != in.Database || saved.RunID != in.RunID || saved.Action != string(in.Action) || saved.ExpectedAttempt != in.ExpectedAttempt {
			return false, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryNever, "This index command ID belongs to a different request.", "index_control_command_conflict")
		}
		return true, nil
	}
	return false, nil
}

func checkLegacyIndexCommandLocked(engine *snapshotData, commandID string) error {
	for key, old := range engine.IndexReceipts {
		if old.CommandID == commandID || legacyIndexReceiptKeyMatches(key, commandID) {
			return indexError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryReconcileFirst, "A historical index command cannot be replayed exactly; inspect the run before trying again.", "legacy_index_control_uncertain")
		}
	}
	return nil
}

// Historical keys were either bare command IDs or length-prefixed writer keys.
// The writer coordinate is evidence only; it is not an authorization gate.
func legacyIndexReceiptKeyMatches(key, commandID string) bool {
	if key == commandID {
		return true
	}
	rest, ok := strings.CutPrefix(key, receiptKeyPrefix)
	if !ok {
		return false
	}
	width, remainder, ok := strings.Cut(rest, ":")
	if !ok {
		return false
	}
	length, err := strconv.Atoi(width)
	if err != nil || length < 0 || length >= len(remainder) || remainder[length] != ':' {
		return false
	}
	return remainder[length+1:] == commandID
}

func (s *IndexService) replayIndexControl(ctx context.Context, in seam.PalaceIndexControl) (seam.PalaceIndexRun, bool, error) {
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceIndexRun{}, false, err
	}
	s.store.mu.Lock()
	engine, err := s.store.readExistingEngineLocked(in.Database)
	if err != nil {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, false, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryReconcileFirst, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	matched, err := lookupIndexControlLocked(engine, in)
	if err != nil || !matched {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, false, err
	}
	run, ok := engine.IndexRuns[in.RunID]
	if !ok || run.Database != in.Database {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, false, indexError(seam.CodeGenerationStale, seam.PhaseReconciliation, seam.RetryReconcileFirst, "The index command was saved but its run is unavailable.", "index_control_run_missing")
	}
	record := engine.IndexControlReplay[in.CommandID]
	if run.State == indexStateInterrupted {
		if failure := s.runtimeFailure(in.Database, in.RunID); failure != "" {
			run.LastError = failure
		}
	}
	observed := indexRunWire(run)
	s.store.mu.Unlock()
	if in.Action == "stop" && run.State == indexStateStopping && run.Attempt == record.AppliedAttempt {
		s.cancelRun(in.Database, in.RunID, record.AppliedAttempt)
	}
	s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true, "action", "index_control", "command_id", in.CommandID, "run_id", in.RunID, "database", in.Database, "outcome", "replayed_observation", "state", run.State)
	return observed, true, nil
}

func (s *IndexService) controlReplayAfterUnlock(ctx context.Context, in seam.PalaceIndexControl) (seam.PalaceIndexRun, error) {
	run, found, err := s.replayIndexControl(ctx, in)
	if err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if !found {
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryReconcileFirst, "The saved index command is unavailable.", "index_control_unavailable")
	}
	return run, nil
}
