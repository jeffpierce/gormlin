package palace

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// runWorker owns one attempt of an index run and ends its one unit event
// (index_run_unit.go) after the attempt's last state is persisted.
func (s *IndexService) runWorker(ctx context.Context, database, runID string, handle *indexWorkerHandle) {
	defer s.wg.Done()
	defer s.releaseHandle(database, handle)
	defer handle.cancel(nil)
	ctx, unit := s.startIndexRunUnit(ctx, database, runID, handle.attempt)
	defer unit.End(nil)
	committed := false         // a record of this attempt reached the snapshot
	var recordCause seam.Cause // the latest record failure, for a partial end
	settle := func() error { return s.settleWorker(ctx, unit, committed, database, runID, handle.attempt) }
	run, err := s.loadRun(database, runID)
	if err != nil {
		s.markRuntimeFailure(database, runID, "The index run could not be read by its owner.")
		indexRunFailed(unit, "startup_failed", seam.PhaseReconciliation, "run_unavailable", err)
		return
	}
	describeIndexRun(unit, run)
	if ctx.Err() != nil || run.State == indexStateStopping {
		settle()
		return
	}
	stop := unit.Stage("persist")
	started, err := s.persistRun(database, runID, func(current *indexRun) {
		if current.State == indexStateQueued {
			current.State, current.CurrentMemoryID, current.UpdatedAt = indexStateRunning, 0, indexNow()
		}
	})
	stop()
	if err != nil {
		s.markRuntimeFailure(database, runID, "The index run could not persist its running state.")
		indexRunFailed(unit, "startup_persist_failed", seam.PhaseCommit, "snapshot_save_failed", err)
		return
	}
	if started.State != indexStateRunning {
		settle()
		return
	}

	queue := indexIDs(run)
	for {
		if len(queue) == 0 && run.Mode == "repair" {
			// A repair run that still has no size probes again (index_repair_dims.go).
			probe, probeErr := s.addNextRepairProbe(database, runID)
			if probeErr != nil {
				s.markRuntimeFailure(database, runID, "The index run halted because progress could not be persisted.")
				indexRunFailed(unit, "probe_persist_failed", seam.PhaseCommit, "snapshot_save_failed", probeErr)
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
			settle()
			return
		}
		run, err = s.loadRun(database, runID)
		if err != nil {
			s.markRuntimeFailure(database, runID, "The index run could not be read by its owner.")
			indexRunFailed(unit, "read_failed", seam.PhaseReconciliation, "run_unavailable", err)
			return
		}
		target, ok := run.Targets[memoryID]
		if !ok || target.State == "succeeded" || target.State == "deleted" || target.State == "failed" {
			continue
		}
		if skip, skipErr := s.skipUnneededRepairTarget(run, target); skipErr != nil {
			s.markRuntimeFailure(database, runID, "The index run halted because progress could not be persisted.")
			unit.Set("memory_id", memoryID)
			indexRunFailed(unit, "skip_persist_failed", seam.PhaseCommit, "snapshot_save_failed", skipErr)
			return
		} else if skip {
			continue
		}
		stop = unit.Stage("persist")
		_, err = s.persistRun(database, runID, func(current *indexRun) { current.CurrentMemoryID, current.UpdatedAt = memoryID, indexNow() })
		stop()
		if err != nil {
			s.markRuntimeFailure(database, runID, "The index run halted because progress could not be persisted.")
			unit.Set("memory_id", memoryID)
			indexRunFailed(unit, "progress_persist_failed", seam.PhaseCommit, "snapshot_save_failed", err)
			return
		}
		unit.Count("records_attempted", 1)
		// The worker is host housekeeping: its derived embed commands key under
		// the worker kind and the RunID, and it never becomes a memory's UpdatedBy.
		captured := withCapturedEmbedding(withIndexRunTrace(workerContext(ctx, WriterKindIndexWorker, run.RunID), run.RunID), run.Config, &run.Profile)
		stop = unit.Stage("embed")
		var receipt seam.PalaceEmbedReceipt
		receipt, err = s.store.embedMemory(captured, seam.PalaceEmbedRequest{CommandID: targetCommandID(run.RunID, memoryID, target.UpdatedAt), Database: database, MemoryID: memoryID}, target.UpdatedAt)
		stop()
		if err == nil && run.Profile.Dimensions == 0 {
			// The first vector supplies the profile dimensions for later repair targets.
			var added []int64
			run, added, err = s.learnRunProfile(database, runID, receipt.Profile)
			if err != nil {
				s.markRuntimeFailure(database, runID, "The index run halted because its embedding profile could not be persisted.")
				unit.Set("memory_id", memoryID)
				indexRunFailed(unit, "profile_persist_failed", seam.PhaseCommit, "snapshot_save_failed", err)
				return
			}
			queue = appendUnqueued(queue, added...)
		}
		if err != nil {
			if indexPersistenceFailure(err) {
				s.markRuntimeFailure(database, runID, "The index run halted because an embedding receipt could not be persisted.")
				unit.Set("memory_id", memoryID)
				indexRunFailed(unit, "embedding_persist_failed", seam.PhaseCommit, "snapshot_save_failed", err)
				return
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				settle()
				return
			}
			if indexStale(err) || indexMemoryMissing(err) {
				if indexMemoryMissing(err) {
					s.store.log.Debug("palace index worker", "module", string(seam.ModulePalace), "action", "reconcile", "run_id", runID,
						"database", database, "memory_id", memoryID, "outcome", "deleted", "cause", "memory_missing")
				}
				stop = unit.Stage("reconcile")
				retry, reconcileErr := s.reconcileIndexTarget(ctx, database, runID, memoryID, target.UpdatedAt, false)
				stop()
				if reconcileErr != nil {
					s.checkpointFailed(ctx, unit, settle, indexCheckpoint{database, runID, memoryID, "reconcile_failed", seam.PhaseReconciliation,
						"reconcile_failed", "The index run could not update the entry for a changed record."}, reconcileErr)
					return
				}
				committed = true
				if retry {
					queue = append(queue, memoryID)
				}
				continue
			}
			code, message := indexIssueFromError(err)
			stop = unit.Stage("persist")
			_, persistErr := s.persistTarget(database, runID, memoryID, "failed", code, cleanIndexMessage(message))
			stop()
			if persistErr != nil {
				s.markRuntimeFailure(database, runID, "The index run halted because progress could not be persisted.")
				unit.Set("memory_id", memoryID)
				indexRunFailed(unit, "failure_persist_failed", seam.PhaseCommit, "snapshot_save_failed", persistErr)
				return
			}
			// Which record failed stays in the run's Issues; the unit counts it and
			// keeps the latest record cause for a partial end.
			committed = true
			unit.Count("records_failed", 1)
			unit.Set("last_record_failure_memory_id", memoryID)
			recordCause = indexRecordCause(err)
			continue
		}
		stop = unit.Stage("reconcile")
		retry, err := s.reconcileIndexTarget(ctx, database, runID, memoryID, target.UpdatedAt, true)
		stop()
		if err != nil {
			s.checkpointFailed(ctx, unit, settle, indexCheckpoint{database, runID, memoryID, "success_persist_failed", seam.PhaseCommit,
				"snapshot_save_failed", "The index run halted because progress could not be persisted."}, err)
			return
		}
		committed = true
		if retry {
			queue = append(queue, memoryID)
		}
	}
	if ctx.Err() != nil {
		settle()
		return
	}
	stop = unit.Stage("persist")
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
	stop()
	if err != nil {
		s.markRuntimeFailure(database, runID, "The index run halted because completion could not be persisted.")
		indexRunFailed(unit, "completion_persist_failed", seam.PhaseCommit, "snapshot_save_failed", err)
		return
	}
	if finished.State == indexStateStopping {
		settle()
		return
	}
	indexRunCompleted(unit, finished, recordCause)
}

// settleWorker persists a stopped or interrupted end and records it on unit.
// It returns the settlement's own failure, if any, so a caller that ends the
// unit on an earlier failure can keep both.
func (s *IndexService) settleWorker(ctx context.Context, unit *diag.Unit, committed bool, database, runID string, attempt int) error {
	hold := s.store.lockFor("index_settle", database)
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	interrupt := closed || (errors.Is(ctx.Err(), context.Canceled) && s.ctx.Err() != nil)
	engine, err := s.store.readExistingEngineLocked(database)
	cause := "snapshot_unavailable"
	var settled indexRun
	if err == nil {
		run, ok := engine.IndexRuns[runID]
		if !ok {
			cause = "run_unavailable"
			err = errors.New("index run unavailable")
		} else if run.Attempt != attempt || !stateIsLive(run.State) {
			hold.unlock()
			indexRunSuperseded(unit, committed)
			return nil
		} else {
			candidate := cloneSnapshot(engine)
			run = candidate.IndexRuns[runID]
			state := indexStateStopped
			if run.State != indexStateStopping && interrupt {
				state = indexStateInterrupted
			}
			run.State, run.CurrentMemoryID, run.UpdatedAt, run.Revision = state, 0, indexNow(), run.Revision+1
			recomputeIndexCounts(&run)
			candidate.IndexRuns[runID] = run
			settled = run
			s.store.engines[database] = candidate
			if _, err = s.store.saveStateLocked(database, frameKindIndexRun, engine, stateTouch{}); err != nil {
				cause = "snapshot_save_failed"
				delete(s.store.engines, database)
			}
		}
	}
	hold.unlock()
	if err != nil {
		s.markRuntimeFailure(database, runID, "The index run could not persist its stopped state.")
		indexRunFailed(unit, "settlement_persist_failed", seam.PhaseCommit, cause, err)
		return err
	}
	s.changed(database)
	if settled.State == indexStateInterrupted {
		// A cancelled host parent can settle this worker before Close runs.
		// The saved interrupted state identifies shutdown in either order.
		unit.SetCause(seam.Cause{Code: seam.CodeCancelled, Source: "internal/palace",
			Type: seam.HostShutdownCauseType, Phase: seam.PhaseCancellation,
			Detail: "Gormlin shut down while this index run was running."})
	}
	indexRunSettled(unit, settled)
	return nil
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
	hold := s.store.lockFor("index_persist_run", database)
	defer hold.unlock()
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
	if _, err := s.store.saveStateLocked(database, frameKindIndexRun, engine, stateTouch{}); err != nil {
		delete(s.store.engines, database)
		return original, err
	}
	s.changed(database)
	return run, nil
}
