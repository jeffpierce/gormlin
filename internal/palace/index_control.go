package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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
	digest := indexControlDigest(in)
	writer := s.store.writerStamp(ctx, "ControlIndex")
	if err := s.reconcileDatabase(in.Database); err != nil {
		return seam.PalaceIndexRun{}, err
	}
	if replay, run, err := s.readControlReceipt(in, digest, writer); err != nil {
		return seam.PalaceIndexRun{}, err
	} else if replay {
		return run, nil
	}
	reserved := false
	if in.Action == "resume" {
		if !s.reserve(in.Database, in.RunID) {
			return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryReconcileFirst, "Another index run is active for this database.", "index_run_active")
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
	if _, found := lookupReceipt(engine.IndexReceipts, writer, in.CommandID, indexReceiptWriter); found != receiptMiss {
		// A concurrent identical control landed after the first read; answer
		// from the receipt path.
		s.store.mu.Unlock()
		_, run, err := s.readControlReceipt(in, digest, writer)
		if err != nil {
			return seam.PalaceIndexRun{}, err
		}
		return run, nil
	}
	run, ok := engine.IndexRuns[in.RunID]
	if !ok || run.Database != in.Database {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, indexError(seam.CodeGenerationStale, seam.PhaseReconciliation, seam.RetryExplicitPolicyOnly, "The requested index run is unavailable.", "run_not_found")
	}
	if run.Attempt != in.ExpectedAttempt {
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, indexError(seam.CodeGenerationStale, seam.PhaseReconciliation, seam.RetryReconcileFirst, "The index run attempt changed. Refresh before controlling it.", "attempt_mismatch")
	}
	run = cloneIndexRun(run)
	if in.Action == "stop" {
		if run.State != indexStateQueued && run.State != indexStateRunning {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, indexError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst, "The index run cannot be stopped in its current state.", "stop_state_invalid")
		}
		run.State, run.Revision, run.UpdatedAt = indexStateStopping, run.Revision+1, indexNow()
	} else {
		if run.State != indexStateStopped && run.State != indexStateInterrupted && run.State != indexStateCompletedErrors {
			s.store.mu.Unlock()
			return seam.PalaceIndexRun{}, indexError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst, "The index run cannot be resumed in its current state.", "resume_state_invalid")
		}
		for id, target := range run.Targets {
			if target.State == "failed" {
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
	receipt := indexCommandReceipt{CommandID: in.CommandID, RequestDigest: digest, Database: in.Database, RunID: run.RunID, Action: in.Action, SavedAt: indexNow(), Writer: stampPtr(writer)}
	candidate.IndexReceipts[receiptKeyFor(receipt.Writer, in.CommandID)] = receipt
	s.store.engines[in.Database] = candidate
	if err := s.store.saveSnapshotLocked(in.Database); err != nil {
		s.store.engines[in.Database] = engine
		s.store.mu.Unlock()
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryReconcileFirst, "The index control could not be persisted.", "snapshot_save_failed")
	}
	s.store.mu.Unlock()
	s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "receipt", true,
		"action", "index_control", "command_id", in.CommandID, "request_digest", digest, "run_id", run.RunID,
		"writer_kind", writer.Kind, "principal", receiptPrincipal(writer), "operation_id", writer.OperationID,
		"database", in.Database, "attempt", run.Attempt, "revision", run.Revision, "outcome", run.State,
		"control", in.Action, "config_revision", run.Profile.ConfigRevision, "model", run.Profile.Model,
		"model_digest", run.Profile.ModelDigest)
	if in.Action == "stop" {
		s.cancelRun(in.Database, run.RunID, in.ExpectedAttempt)
		return indexRunWire(run), nil
	}
	if !s.launch(in.Database, run.RunID, run.Attempt) {
		return seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseValidation, seam.RetryReconcileFirst, "The index owner is closing.", "service_closing")
	}
	reserved = false
	return indexRunWire(run), nil
}

func (s *IndexService) cancelRun(database, runID string, attempt int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if handle := s.active[database]; handle != nil && handle.runID == runID && handle.attempt == attempt && handle.cancel != nil {
		handle.cancel()
	}
}

func recomputeIndexCounts(run *indexRun) {
	run.Total = len(run.Targets)
	run.Pending, run.Succeeded, run.Failed, run.Stale = 0, 0, 0, 0
	for _, target := range run.Targets {
		switch target.State {
		case "succeeded":
			run.Succeeded++
		case "failed":
			run.Failed++
		case "stale":
			run.Stale++
		default:
			run.Pending++
		}
	}
}
