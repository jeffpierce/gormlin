package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// replayIndexStart uses the command coordinates already retained on each run.
// It returns the current observation, not the original admission response.
func (s *IndexService) replayIndexStart(ctx context.Context, in seam.PalaceIndexStart, key string) (seam.PalaceIndexRun, bool, error) {
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceIndexRun{}, false, err
	}
	s.store.mu.Lock()
	engine, err := s.store.readExistingEngineLocked(in.Database)
	if err != nil {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, false, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetrySafeAfterBackoff, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	matched, found, err := findIndexStartLocked(engine, in, key)
	if err != nil || !found {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, false, err
	}
	run := indexRunWire(matched)
	s.store.mu.Unlock()
	return s.indexStartObservation(in, run), true, nil
}

// The caller holds store.mu. A start replays only the run saved under the same
// caller key (principal and command_id); the same command_id from another
// caller is a new command. A run saved without a key never replays.
func findIndexStartLocked(engine *snapshotData, in seam.PalaceIndexStart, key string) (indexRun, bool, error) {
	if err := checkLegacyIndexCommandLocked(engine, key, in.CommandID); err != nil {
		return indexRun{}, false, err
	}
	if _, occupied := engine.IndexControlReplay[key]; occupied {
		return indexRun{}, false, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryNever, "This index command ID belongs to a control request.", "index_command_conflict")
	}
	var matched indexRun
	count := 0
	for _, run := range engine.IndexRuns {
		if run.Database == in.Database && run.CommandKey == key {
			matched = run
			count++
		}
	}
	if count > 1 {
		return indexRun{}, false, indexError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryAfterUserAction, "More than one index run has this command ID; inspect the retained runs before retrying.", "ambiguous_start_command")
	}
	if count == 0 {
		return indexRun{}, false, nil
	}
	if matched.Archive != string(in.Archive) || matched.Mode != string(in.Mode) {
		return indexRun{}, false, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryNever, "This index command ID belongs to a different request.", "start_command_conflict")
	}
	return matched, true, nil
}

func (s *IndexService) indexStartObservation(in seam.PalaceIndexStart, run seam.PalaceIndexRun) seam.PalaceIndexRun {
	if run.State == seam.PalaceIndexState(indexStateInterrupted) {
		if failure := s.runtimeFailure(in.Database, run.RunID); failure != "" {
			run.LastError = failure
		}
	}
	s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true,
		"action", "index_start", "command_id", in.CommandID, "run_id", run.RunID,
		"database", in.Database, "outcome", "replayed_observation", "state", run.State)
	return run
}
