package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// indexPreparation is a live owner observation, not a saved index run. Its
// profile and target set are not known until the probe and admission complete.
// commandID and commandKey are the start's own command and its caller's key.
type indexPreparation struct {
	run        seam.PalaceIndexRun
	commandID  string
	commandKey string
	cancel     context.CancelFunc
	stopping   bool
}

func (s *IndexService) reservePreparation(in seam.PalaceIndexStart, runID, key string, cancel context.CancelFunc) bool {
	s.mu.Lock()
	_, occupied := s.active[in.Database]
	if s.closed || occupied {
		s.mu.Unlock()
		return false
	}
	now := indexNow()
	run := seam.PalaceIndexRun{RunID: runID, Database: in.Database, Attempt: 1,
		State: seam.PalaceIndexState(indexStateQueued), Mode: in.Mode, Archive: in.Archive,
		CreatedAt: now, UpdatedAt: now, Preparing: true, Issues: []seam.PalaceIndexIssue{}}
	s.active[in.Database] = &indexWorkerHandle{runID: runID, attempt: 1, preparing: &indexPreparation{run: run, commandID: in.CommandID, commandKey: key, cancel: cancel}}
	s.wg.Add(1)
	s.mu.Unlock()
	s.changed(in.Database)
	s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true,
		"action", "index_prepare", "command_id", in.CommandID, "run_id", runID, "database", in.Database, "outcome", "preparing")
	return true
}

func (s *IndexService) preparationStatus(database, runID string) (seam.PalaceIndexRun, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	handle := s.active[database]
	if handle == nil || handle.preparing == nil || (runID != "" && handle.runID != runID) {
		return seam.PalaceIndexRun{}, false
	}
	return handle.preparing.run, true
}

// stopPreparation cancels only the exact still-probing owner. Once admission
// has crossed the durable fence, ordinary ControlIndex stops the saved run.
func (s *IndexService) stopPreparation(ctx context.Context, in seam.PalaceIndexControl, key string) (seam.PalaceIndexRun, bool, error) {
	s.store.mu.Lock()
	engine, err := s.store.readExistingEngineLocked(in.Database)
	if err != nil {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, false, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetrySafeAfterBackoff, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	matched, err := lookupIndexControlLocked(engine, in, key)
	if matched || err != nil {
		s.store.mu.Unlock()
		if err != nil {
			return seam.PalaceIndexRun{}, true, err
		}
		run, replayErr := s.controlReplayAfterUnlock(ctx, in, key)
		return run, true, replayErr
	}
	s.mu.Lock()
	handle := s.active[in.Database]
	if handle == nil || handle.preparing == nil || handle.runID != in.RunID || handle.preparing.stopping {
		s.mu.Unlock()
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, false, nil
	}
	if key == handle.preparing.commandKey {
		s.mu.Unlock()
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, true, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryNever, "This index command ID belongs to the preparing start request.", "index_command_conflict")
	}
	if err := memoryContext(ctx); err != nil {
		s.mu.Unlock()
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, true, err
	}
	preparing := handle.preparing
	observed := preparing.run
	run := indexRun{RunID: observed.RunID, CommandID: preparing.commandID, CommandKey: preparing.commandKey, Database: observed.Database,
		Archive: string(observed.Archive), Mode: string(observed.Mode), State: indexStateStopping,
		PreparationOnly: true, Revision: 1, Sequence: nextIndexRunSequence(engine), Attempt: observed.Attempt, CreatedAt: observed.CreatedAt,
		UpdatedAt: indexNow(), LastError: "Preparation was cancelled before profile capture. Wait for it to finish, then start a new run.",
		Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
	if _, occupied := engine.IndexRuns[in.RunID]; occupied {
		s.mu.Unlock()
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, true, indexError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryAfterUserAction, "The preparing index run ID is already in use.", "preparation_run_conflict")
	}
	candidate := cloneSnapshot(engine)
	candidate.IndexRuns[run.RunID] = run
	record := indexControlRecordFor(in)
	record.AppliedAttempt = run.Attempt
	candidate.IndexControlReplay[key] = record
	s.store.engines[in.Database] = candidate
	err = s.store.saveSnapshotLocked(in.Database)
	if err != nil {
		delete(s.store.engines, in.Database)
	}
	preparing.stopping = true
	preparing.run.State = seam.PalaceIndexState(indexStateStopping)
	preparing.run.UpdatedAt = run.UpdatedAt
	cancel := preparing.cancel
	s.mu.Unlock()
	s.store.mu.Unlock()
	cancel()
	s.changed(in.Database)
	if err != nil {
		return seam.PalaceIndexRun{}, true, indexError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetrySafeNow, "The preparation Stop outcome could not be confirmed. Refresh and retry the same command.", "snapshot_save_failed")
	}
	s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true,
		"action", "index_prepare_stop", "command_id", in.CommandID, "run_id", in.RunID, "database", in.Database, "retained_control_commands", len(candidate.IndexControlReplay), "outcome", "stopping")
	return indexRunWire(run), true, nil
}

// Called after the capture has returned; until then stopping is not settled.
func (s *IndexService) settlePreparationOnRelease(database, runID string) {
	s.mu.Lock()
	handle := s.active[database]
	stopping := handle != nil && handle.runID == runID && handle.preparing != nil && handle.preparing.stopping
	s.mu.Unlock()
	if !stopping {
		return
	}
	s.store.mu.Lock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err == nil {
		run, ok := engine.IndexRuns[runID]
		if ok && run.PreparationOnly && run.State == indexStateStopping {
			candidate := cloneSnapshot(engine)
			run.State, run.Revision, run.UpdatedAt = indexStateStopped, run.Revision+1, indexNow()
			candidate.IndexRuns[runID] = run
			s.store.engines[database] = candidate
			if err = s.store.saveSnapshotLocked(database); err != nil {
				delete(s.store.engines, database)
			}
		}
	}
	s.store.mu.Unlock()
	if err != nil {
		s.markRuntimeFailure(database, runID, "The stopped preparation state could not be confirmed; refresh to see its current state.")
		s.store.semanticDiagnostic("error", "palace index maintenance", "module", "palace", "receipt", true, "action", "index_prepare_stop", "database", database, "run_id", runID, "outcome", "settlement_unconfirmed", "cause", "snapshot_save_failed")
	}
}
