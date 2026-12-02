package palace

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// reconcileIndexTarget atomically compares the current record and the captured
// target after an embedding or stale response. A changed record is requeued
// under the run's original profile; a removed record settles as deleted.
func (s *IndexService) reconcileIndexTarget(ctx context.Context, database, runID string, id int64, expected string, embedded bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	hold := s.store.lockFor("index_reconcile_target", database)
	defer hold.unlock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err != nil {
		return false, err
	}
	run, ok := engine.IndexRuns[runID]
	if !ok {
		return false, errors.New("index run unavailable")
	}
	if run.State == indexStateStopping || ctx.Err() != nil {
		return false, context.Canceled
	}
	target, ok := run.Targets[id]
	if !ok {
		return false, errors.New("index target unavailable")
	}
	// This run's targets and issues are copied, no other run's; the frame
	// diff reads only this target (stateTouch.runTargets).
	c := s.store.shareLocked("index_reconcile_target", database, engine)
	run, _ = c.run(runID)
	target = run.Targets[id]
	current := engine.Memories[id]
	retry, outcome := false, "succeeded"
	switch {
	case current == nil:
		target.State, target.Code, target.Message = "deleted", "memory_deleted", "The record was deleted before indexing settled."
		run.Issues[id] = issueFromTarget(target)
		outcome = "deleted"
	case current.UpdatedAt.UTC().Format(time.RFC3339Nano) != expected || !embedded:
		target.UpdatedAt = current.UpdatedAt.UTC().Format(time.RFC3339Nano)
		target.State, target.Code, target.Message = "", "", ""
		delete(run.Issues, id)
		retry, outcome = true, "requeued_current_revision"
	default:
		target.State, target.Code, target.Message = "succeeded", "", ""
		delete(run.Issues, id)
	}
	run.Targets[id] = target
	recomputeIndexCounts(&run)
	run.CurrentMemoryID, run.UpdatedAt, run.Revision = 0, indexNow(), run.Revision+1
	c.next.IndexRuns[runID] = run
	if err := ctx.Err(); err != nil {
		return false, err
	}
	s.store.engines[database] = c.next
	if _, err := s.store.saveStateLocked(database, frameKindIndexRun, engine, stateTouch{run: runID, runTargets: []int64{id}}); err != nil {
		delete(s.store.engines, database)
		return false, err
	}
	s.changed(database)
	// The worker attempt's unit event carries the per-record tally.
	diag.UnitFrom(ctx).Count("records_"+outcome, 1)
	return retry, nil
}
