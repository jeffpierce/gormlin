package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// indexCommandKey is the per-caller identity of one index start.
func indexCommandKey(writer seam.WriterStamp, commandID string) string {
	return receiptKeyFor(&writer, commandID)
}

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
// caller is a new command. A run saved without a key never replays. When more
// than one run has the key, the newest one is the answer.
func findIndexStartLocked(engine *snapshotData, in seam.PalaceIndexStart, key string) (indexRun, bool, error) {
	var matched indexRun
	count := 0
	for _, run := range engine.IndexRuns {
		if run.Database != in.Database || run.CommandKey != key {
			continue
		}
		if count == 0 || run.Sequence > matched.Sequence || (run.Sequence == matched.Sequence && run.CreatedAt > matched.CreatedAt) {
			matched = run
		}
		count++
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
