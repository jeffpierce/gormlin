package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ControlIndex acts at once on the named run (or the current one): no attempt or
// revision precondition (gormlin:189). Stop on a run that is not live and resume
// on a live run return its state unchanged, so repeating either is harmless.
func (s *IndexService) ControlIndex(ctx context.Context, in seam.PalaceIndexControl) (seam.PalaceIndexRun, error) {
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if err := validIndexControl(in); err != nil {
		return seam.PalaceIndexRun{}, indexError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The index control request is invalid.", err.Error())
	}
	if s == nil || s.store == nil {
		return seam.PalaceIndexRun{}, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The Palace index service is unavailable.", "store_unavailable")
	}
	writer := s.store.writerStamp(ctx, "ControlIndex")
	key := indexCommandKey(writer, in.CommandID)
	if err := s.reconcileDatabase(in.Database); err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if in.RunID == "" {
		runID, err := s.currentIndexRunID(in.Database, string(in.Action))
		if err != nil {
			return seam.PalaceIndexRun{}, err
		}
		in.RunID = runID
	}
	if run, found, err := s.replayIndexControl(ctx, in, key); found || err != nil {
		return run, err
	}
	if in.Action == "stop" {
		if preparing, handled, err := s.stopPreparation(ctx, in, key); handled || err != nil {
			return preparing, err
		}
	}
	reserved := false
	if in.Action == "resume" {
		if !s.reserve(in.Database, in.RunID) {
			if run, found, err := s.replayIndexControl(ctx, in, key); found || err != nil {
				return run, err
			}
			if s.hasActiveRun(in.Database, in.RunID) {
				return s.controlUnchanged(ctx, in, "already_live")
			}
			return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetrySafeAfterBackoff, "Another index run is active for this database.", "index_run_active")
		}
		reserved = true
		defer func() {
			if reserved {
				s.releaseReservation(in.Database, in.RunID)
			}
		}()
	}
	s.store.mu.Lock()
	engine, err := s.store.readExistingEngineLocked(in.Database)
	if err != nil {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	if matched, err := lookupIndexControlLocked(engine, in, key); matched || err != nil {
		s.store.mu.Unlock()
		if err != nil {
			return seam.PalaceIndexRun{}, err
		}
		return s.controlReplayAfterUnlock(ctx, in, key)
	}
	run, ok := engine.IndexRuns[in.RunID]
	if !ok || run.Database != in.Database {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, indexError(seam.CodeGenerationStale, seam.PhaseReconciliation, seam.RetryExplicitPolicyOnly, "The requested index run is unavailable.", "run_not_found")
	}
	run = cloneIndexRun(run)
	replacedUpdatedAt, replacedState, replacedAttempt := run.UpdatedAt, run.State, run.Attempt
	if in.Action == "stop" {
		if run.State != indexStateQueued && run.State != indexStateRunning {
			s.store.mu.Unlock()
			if run.State == indexStateStopping {
				s.cancelRun(in.Database, run.RunID, run.Attempt)
			}
			return s.controlUnchangedRun(in, writer, run, "not_live"), nil
		}
		run.State, run.Revision, run.UpdatedAt = indexStateStopping, run.Revision+1, indexNow()
	} else {
		if run.PreparationOnly {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, indexError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryNever, "Preparation stopped before a profile was captured. Start a new index run.", "preparation_not_resumable")
		}
		if stateIsLive(run.State) {
			s.store.mu.Unlock()
			return s.controlUnchangedRun(in, writer, run, "already_live"), nil
		}
		if run.State != indexStateStopped && run.State != indexStateInterrupted && run.State != indexStateCompletedErrors {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, indexError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryAfterUserAction, "This index run already finished; start a new run to index again.", "resume_state_invalid")
		}
		for id, target := range run.Targets {
			if target.State == "failed" || target.State == "stale" {
				target.State, target.Code, target.Message = "", "", ""
				run.Targets[id] = target
				delete(run.Issues, id)
			}
		}
		recomputeIndexCounts(&run)
		run.Attempt, run.Revision, run.State, run.CurrentMemoryID, run.LastError = run.Attempt+1, run.Revision+1, indexStateQueued, 0, ""
		run.UpdatedAt = indexNow()
	}
	candidate := cloneSnapshot(engine)
	candidate.IndexRuns[run.RunID] = run
	record := indexControlRecordFor(in)
	record.AppliedAttempt = run.Attempt
	candidate.IndexControlReplay[key] = record
	if err := memoryContext(ctx); err != nil {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, err
	}
	s.store.engines[in.Database] = candidate
	if err := s.store.saveSnapshotLocked(in.Database); err != nil {
		delete(s.store.engines, in.Database)
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetrySafeAfterBackoff, "The index control could not be persisted.", "snapshot_save_failed")
	}
	s.changed(in.Database)
	s.store.mu.Unlock()
	s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true,
		"action", "index_control", "command_id", in.CommandID, "run_id", run.RunID,
		"writer_kind", writer.Kind, "principal", receiptPrincipal(writer), "operation_id", writer.OperationID,
		"database", in.Database, "attempt", run.Attempt, "revision", run.Revision, "outcome", run.State,
		"replaced_updated_at", replacedUpdatedAt, "replaced_state", replacedState, "replaced_attempt", replacedAttempt,
		"control", in.Action, "retained_control_commands", len(candidate.IndexControlReplay), "config_revision", run.Profile.ConfigRevision, "model", run.Profile.Model,
		"model_digest", run.Profile.ModelDigest)
	if in.Action == "stop" {
		s.cancelRun(in.Database, run.RunID, run.Attempt)
		return indexRunWire(run), nil
	}
	if !s.launch(in.Database, run.RunID, run.Attempt) {
		return seam.PalaceIndexRun{}, indexError(seam.CodeRouteUnavailable, seam.PhaseReconciliation, seam.RetrySafeNow, "Resume was saved, but its worker could not start. Refresh or retry the same command.", "resume_owner_unavailable")
	}
	reserved = false
	return indexRunWire(run), nil
}

func (s *IndexService) cancelRun(database, runID string, attempt int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if handle := s.active[database]; handle != nil && handle.runID == runID && handle.attempt == attempt && handle.cancel != nil {
		handle.cancel()
		return true
	}
	return false
}

func recomputeIndexCounts(run *indexRun) {
	run.Total = len(run.Targets)
	run.Pending, run.Succeeded, run.Failed, run.Stale, run.Deleted = 0, 0, 0, 0, 0
	for _, target := range run.Targets {
		switch target.State {
		case "succeeded":
			run.Succeeded++
		case "failed":
			run.Failed++
		case "stale":
			run.Stale++
		case "deleted":
			run.Deleted++
		default:
			run.Pending++
		}
	}
}
