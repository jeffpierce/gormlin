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
		s.settleWorker(ctx, database, runID, handle.attempt)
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
		s.settleWorker(ctx, database, runID, handle.attempt)
		return
	}

	queue := indexIDs(run)
	for {
		if len(queue) == 0 && run.Mode == "repair" {
			// A repair run that still has no size probes again (index_repair_dims.go).
			probe, probeErr := s.addNextRepairProbe(database, runID)
			if probeErr != nil {
				s.markRuntimeFailure(database, runID, "The index run halted because progress could not be persisted.")
				s.indexDiagnostic("error", runID, database, "probe_persist_failed", "snapshot_save_failed")
				return
			}
			if probe != 0 {
				queue = append(queue, probe)
			}
		}
		if len(queue) == 0 {
			break
		}
		memoryID := queue[0]
		queue = queue[1:]
		if ctx.Err() != nil {
			s.settleWorker(ctx, database, runID, handle.attempt)
			return
		}
		run, err = s.loadRun(database, runID)
		if err != nil {
			s.markRuntimeFailure(database, runID, "The index run could not be read by its owner.")
			s.indexDiagnostic("error", runID, database, "read_failed", "run_unavailable")
			return
		}
		target, ok := run.Targets[memoryID]
		// A failed target was already tried in this attempt (resume resets
		// failures to pending), so it is not tried again before the run ends.
		if !ok || target.State == "succeeded" || target.State == "deleted" || target.State == "failed" {
			continue
		}
		if skip, skipErr := s.skipUnneededRepairTarget(run, target); skipErr != nil {
			s.markRuntimeFailure(database, runID, "The index run halted because progress could not be persisted.")
			s.indexRecordDiagnostic("error", run, target, "skip_persist_failed", "snapshot_save_failed")
			return
		} else if skip {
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
		var receipt seam.PalaceEmbedReceipt
		receipt, err = s.store.embedMemory(captured, seam.PalaceEmbedRequest{CommandID: targetCommandID(run.RunID, memoryID, target.UpdatedAt), Database: database, MemoryID: memoryID}, target.UpdatedAt)
		if err == nil && run.Profile.Dimensions == 0 {
			// The run's profile gains the dimensions of the first vector it really
			// produced; a repair run adds what that size makes a target
			// (index_repair_dims.go). A digest is never required (jeff 2026-11-27 14:58).
			var added []int64
			if run, added, err = s.learnRunProfile(database, runID, receipt.Profile); err != nil {
				s.markRuntimeFailure(database, runID, "The index run halted because its embedding profile could not be persisted.")
				s.indexRecordDiagnostic("error", run, target, "profile_persist_failed", "snapshot_save_failed")
				return
			}
			queue = appendUnqueued(queue, added...)
		}
		if err != nil {
			if indexPersistenceFailure(err) {
				s.markRuntimeFailure(database, runID, "The index run halted because an embedding receipt could not be persisted.")
				s.indexRecordDiagnostic("error", run, target, "embedding_persist_failed", "snapshot_save_failed")
				return
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				s.settleWorker(ctx, database, runID, handle.attempt)
				return
			}
			if indexStale(err) {
				retry, reconcileErr := s.reconcileIndexTarget(ctx, database, runID, memoryID, target.UpdatedAt, false)
				if reconcileErr != nil {
					if ctx.Err() != nil || errors.Is(reconcileErr, context.Canceled) {
						s.settleWorker(ctx, database, runID, handle.attempt)
					} else {
						s.markRuntimeFailure(database, runID, "The index run could not update the entry for a changed record.")
						s.indexDiagnostic("error", runID, database, "reconcile_failed", errorCause(reconcileErr))
					}
					return
				}
				if retry {
					queue = append(queue, memoryID)
				}
				continue
			}
			code, message := indexIssueFromError(err)
			if _, err = s.persistTarget(database, runID, memoryID, "failed", code, cleanIndexMessage(message)); err != nil {
				s.markRuntimeFailure(database, runID, "The index run halted because progress could not be persisted.")
				s.indexDiagnostic("error", runID, database, "failure_persist_failed", "snapshot_save_failed")
				return
			}
			s.indexRecordDiagnostic("error", run, target, "failed", code)
			continue
		}
		retry, err := s.reconcileIndexTarget(ctx, database, runID, memoryID, target.UpdatedAt, true)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				s.settleWorker(ctx, database, runID, handle.attempt)
				return
			}
			s.markRuntimeFailure(database, runID, "The index run halted because progress could not be persisted.")
			s.indexDiagnostic("error", runID, database, "success_persist_failed", "snapshot_save_failed")
			return
		}
		if retry {
			queue = append(queue, memoryID)
		} else {
			s.indexRecordDiagnostic("info", run, target, "settled", "")
		}
	}
	if ctx.Err() != nil {
		s.settleWorker(ctx, database, runID, handle.attempt)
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
		s.settleWorker(ctx, database, runID, handle.attempt)
	}
}

func (s *IndexService) settleWorker(ctx context.Context, database, runID string, attempt int) {
	s.store.mu.Lock()
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	interrupt := closed || (errors.Is(ctx.Err(), context.Canceled) && s.ctx.Err() != nil)
	engine, err := s.store.readExistingEngineLocked(database)
	cause, outcome := "snapshot_unavailable", ""
	if err == nil {
		run, ok := engine.IndexRuns[runID]
		if !ok {
			cause = "run_unavailable"
			err = errors.New("index run unavailable")
		} else if run.Attempt != attempt || !stateIsLive(run.State) {
			s.store.mu.Unlock()
			s.indexDiagnostic("info", runID, database, "settlement_skipped", "attempt_or_state_changed")
			return
		} else {
			candidate := cloneSnapshot(engine)
			run = candidate.IndexRuns[runID]
			state := indexStateStopped
			if run.State != indexStateStopping && interrupt {
				state = indexStateInterrupted
			}
			outcome = state
			run.State, run.CurrentMemoryID, run.UpdatedAt, run.Revision = state, 0, indexNow(), run.Revision+1
			recomputeIndexCounts(&run)
			candidate.IndexRuns[runID] = run
			s.store.engines[database] = candidate
			if err = s.store.saveSnapshotLocked(database); err != nil {
				cause = "snapshot_save_failed"
				delete(s.store.engines, database)
			}
		}
	}
	s.store.mu.Unlock()
	if err != nil {
		s.markRuntimeFailure(database, runID, "The index run could not persist its stopped state.")
		s.indexDiagnostic("error", runID, database, "settlement_persist_failed", cause)
	} else {
		s.changed(database)
		s.store.semanticDiagnostic("info", "palace index maintenance", "module", "palace", "action", "index_settle", "database", database, "run_id", runID, "attempt", attempt, "outcome", outcome)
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
	return s.persistRunIn(database, runID, func(run *indexRun, _ map[int64]*Memory) { mutate(run) })
}

func (s *IndexService) releaseHandle(database string, handle *indexWorkerHandle) {
	released := false
	s.mu.Lock()
	if current, ok := s.active[database]; ok && current == handle {
		delete(s.active, database)
		released = true
	}
	s.mu.Unlock()
	if released {
		s.changed(database)
	}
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
