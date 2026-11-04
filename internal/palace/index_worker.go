package palace

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *IndexService) runWorker(ctx context.Context, database, runID string, handle *indexWorkerHandle) {
	defer s.wg.Done()
	defer s.releaseHandle(database, handle)
	defer handle.cancel()
	run, err := s.loadRun(database, runID)
	if err != nil {
		s.markRuntimeFailure(database, runID, "The index run could not be read by its owner.")
		s.indexDiagnostic("error", runID, database, "startup_failed", "run_unavailable")
		return
	}
	if ctx.Err() != nil || run.State == indexStateStopping {
		s.settleWorker(ctx, database, runID)
		return
	}
	started, err := s.persistRun(database, runID, func(current *indexRun) {
		if current.State == indexStateQueued {
			current.State, current.CurrentMemoryID, current.UpdatedAt = indexStateRunning, 0, indexNow()
		}
	})
	if err != nil {
		s.markRuntimeFailure(database, runID, "The index run could not persist its running state.")
		s.indexDiagnostic("error", runID, database, "startup_persist_failed", "snapshot_save_failed")
		return
	}
	if started.State != indexStateRunning {
		s.settleWorker(ctx, database, runID)
		return
	}

	for _, memoryID := range indexIDs(run) {
		if ctx.Err() != nil {
			s.settleWorker(ctx, database, runID)
			return
		}
		run, err = s.loadRun(database, runID)
		if err != nil {
			s.markRuntimeFailure(database, runID, "The index run could not be read by its owner.")
			s.indexDiagnostic("error", runID, database, "read_failed", "run_unavailable")
			return
		}
		target, ok := run.Targets[memoryID]
		if !ok || target.State == "succeeded" || target.State == "stale" {
			continue
		}
		if _, err = s.persistRun(database, runID, func(current *indexRun) { current.CurrentMemoryID, current.UpdatedAt = memoryID, indexNow() }); err != nil {
			s.markRuntimeFailure(database, runID, "The index run halted because progress could not be persisted.")
			s.indexRecordDiagnostic("error", run, target, "progress_persist_failed", "snapshot_save_failed")
			return
		}
		s.indexRecordDiagnostic("info", run, target, "progress", "")
		// The worker is host housekeeping: its derived embed commands key under
		// the worker kind and the RunID, and it never becomes a memory's UpdatedBy.
		captured := withCapturedEmbedding(withIndexRunTrace(workerContext(ctx, WriterKindIndexWorker, run.RunID), run.RunID), run.Config, &run.Profile)
		_, err = s.store.EmbedMemory(captured, seam.PalaceEmbedRequest{CommandID: targetCommandID(run.RunID, memoryID, target.UpdatedAt), Database: database, MemoryID: memoryID, ExpectedUpdatedAt: target.UpdatedAt})
		if err != nil {
			if indexPersistenceFailure(err) {
				s.markRuntimeFailure(database, runID, "The index run halted because an embedding receipt could not be persisted.")
				s.indexRecordDiagnostic("error", run, target, "embedding_persist_failed", "snapshot_save_failed")
				return
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				s.settleWorker(ctx, database, runID)
				return
			}
			code, message := indexIssueFromError(err)
			state := "failed"
			if indexStale(err) {
				state = "stale"
			}
			if _, err = s.persistTarget(database, runID, memoryID, state, code, cleanIndexMessage(message)); err != nil {
				s.markRuntimeFailure(database, runID, "The index run halted because progress could not be persisted.")
				s.indexDiagnostic("error", runID, database, "failure_persist_failed", "snapshot_save_failed")
				return
			}
			s.indexRecordDiagnostic("error", run, target, state, code)
			continue
		}
		if _, err = s.persistTarget(database, runID, memoryID, "succeeded", "", ""); err != nil {
			s.markRuntimeFailure(database, runID, "The index run halted because progress could not be persisted.")
			s.indexDiagnostic("error", runID, database, "success_persist_failed", "snapshot_save_failed")
			return
		}
		s.indexRecordDiagnostic("info", run, target, "succeeded", "")
	}
	if ctx.Err() != nil {
		s.settleWorker(ctx, database, runID)
		return
	}
	finished, err := s.persistRun(database, runID, func(current *indexRun) {
		if current.State == indexStateStopping {
			return
		}
		recomputeIndexCounts(current)
		current.CurrentMemoryID, current.UpdatedAt = 0, indexNow()
		if current.Failed > 0 || current.Stale > 0 {
			current.State = indexStateCompletedErrors
		} else {
			current.State, current.LastError = indexStateCompleted, ""
		}
	})
	if err != nil {
		s.markRuntimeFailure(database, runID, "The index run halted because completion could not be persisted.")
		s.indexDiagnostic("error", runID, database, "completion_persist_failed", "snapshot_save_failed")
		return
	}
	if finished.State == indexStateStopping {
		s.settleWorker(ctx, database, runID)
	}
}

func (s *IndexService) settleWorker(ctx context.Context, database, runID string) {
	state := indexStateStopped
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed || (errors.Is(ctx.Err(), context.Canceled) && s.ctx.Err() != nil) {
		state = indexStateInterrupted
	}
	if _, err := s.persistRun(database, runID, func(run *indexRun) {
		run.State, run.CurrentMemoryID, run.UpdatedAt = state, 0, indexNow()
		recomputeIndexCounts(run)
	}); err != nil {
		s.markRuntimeFailure(database, runID, "The index run could not persist its stopped state.")
		s.indexDiagnostic("error", runID, database, "settlement_persist_failed", "snapshot_save_failed")
	}
}

func (s *IndexService) loadRun(database, runID string) (indexRun, error) {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err != nil {
		return indexRun{}, err
	}
	run, ok := engine.IndexRuns[runID]
	if !ok {
		return indexRun{}, errors.New("index run unavailable")
	}
	return cloneIndexRun(run), nil
}

func (s *IndexService) persistTarget(database, runID string, id int64, state, code, message string) (indexRun, error) {
	return s.persistRun(database, runID, func(run *indexRun) {
		target := run.Targets[id]
		target.State, target.Code, target.Message = state, code, message
		run.Targets[id] = target
		if state == "failed" || state == "stale" {
			run.Issues[id] = issueFromTarget(target)
		} else {
			delete(run.Issues, id)
		}
		recomputeIndexCounts(run)
		run.CurrentMemoryID, run.UpdatedAt = 0, indexNow()
		if state == "failed" {
			run.LastError = message
		}
	})
}

func (s *IndexService) persistRun(database, runID string, mutate func(*indexRun)) (indexRun, error) {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err != nil {
		return indexRun{}, err
	}
	original := engine.IndexRuns[runID]
	candidate := cloneSnapshot(engine)
	run, ok := candidate.IndexRuns[runID]
	if !ok {
		return indexRun{}, errors.New("index run unavailable")
	}
	mutate(&run)
	run.Revision++
	candidate.IndexRuns[runID] = run
	s.store.engines[database] = candidate
	if err := s.store.saveSnapshotLocked(database); err != nil {
		s.store.engines[database] = engine
		return original, err
	}
	s.changed(database)
	return run, nil
}

func (s *IndexService) releaseHandle(database string, handle *indexWorkerHandle) {
	s.mu.Lock()
	if current, ok := s.active[database]; ok && current == handle {
		delete(s.active, database)
	}
	s.mu.Unlock()
	s.wakeAuto(database)
}
func (s *IndexService) indexDiagnostic(level, runID, database, outcome, cause string) {
	s.store.semanticDiagnostic(level, "palace index maintenance", "module", "palace", "receipt", true, "action", "index", "run_id", runID, "database", database, "outcome", outcome, "cause", cause)
}

func (s *IndexService) indexRecordDiagnostic(level string, run indexRun, target indexTarget, outcome, cause string) {
	s.store.semanticDiagnostic(level, "palace index maintenance", "module", "palace", "receipt", true,
		"action", "index_record", "run_id", run.RunID, "database", run.Database, "memory_id", target.MemoryID,
		"source_updated_at", target.UpdatedAt, "config_revision", run.Profile.ConfigRevision,
		"model", run.Profile.Model, "model_digest", run.Profile.ModelDigest, "outcome", outcome, "cause", cause)
}
