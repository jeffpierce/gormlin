package palace

// What an index run commits together with an embedding, and the guards the
// worker and the commit apply under the Store lock (embed round 7).

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// indexRunCommitRefused reports, under the Store lock, that an embedding the
// index worker made must not be committed: its run is gone or no longer
// running. Stop can persist stopping after the worker's last context check and
// before the commit takes the lock; the run's own state is then the only sign.
func indexRunCommitRefused(ctx context.Context, engine *snapshotData) bool {
	runID, _ := ctx.Value(indexRunTraceKey{}).(string)
	if runID == "" {
		return false
	}
	run, ok := engine.IndexRuns[runID]
	return !ok || run.State != indexStateRunning
}

// appendUnqueued appends each ID not already waiting in the queue, so one
// target is visited once per pass: a second visit could retry a failed embed
// within the same attempt and erase its failure.
func appendUnqueued(queue []int64, ids ...int64) []int64 {
	waiting := make(map[int64]bool, len(queue))
	for _, id := range queue {
		waiting[id] = true
	}
	for _, id := range ids {
		if !waiting[id] {
			waiting[id] = true
			queue = append(queue, id)
		}
	}
	return queue
}

// learnFirstProfileInCommit puts what a run's first embedding teaches it into the
// same snapshot save as the vector: the run's profile, the target's success and,
// for a repair run, the targets that size implies. With two saves, a restart
// between them resumed a run that had a committed vector but no dimensions, and
// it re-embedded that row, overwriting the vector it should have learned from.
// Only the index worker's own command for that exact pending target qualifies.
func learnFirstProfileInCommit(ctx context.Context, c *engineCOW, in seam.PalaceEmbedRequest, profile seam.PalaceEmbeddingProfile) {
	runID, _ := ctx.Value(indexRunTraceKey{}).(string)
	run, ok := c.next.IndexRuns[runID]
	if runID == "" || !ok || run.Profile.Dimensions != 0 || run.State != indexStateRunning || profile.Dimensions < 1 {
		return
	}
	target, ok := run.Targets[in.MemoryID]
	if !ok || target.State != "" || targetCommandID(runID, in.MemoryID, target.UpdatedAt) != in.CommandID {
		return
	}
	run = cloneIndexRun(run)
	run.Profile = profile
	target.State, target.Code, target.Message = "succeeded", "", ""
	run.Targets[in.MemoryID] = target
	delete(run.Issues, in.MemoryID)
	addRepairSizeTargets(&run, c.next.Memories)
	recomputeIndexCounts(&run)
	run.Revision++
	run.UpdatedAt = indexNow()
	c.indexRuns()[runID] = run
}

// persistRun saves mutate's change to the run, which may write its targets
// and issues: that run's two maps are copied first, and no other run's.
func (s *IndexService) persistRun(database, runID string, mutate func(*indexRun)) (indexRun, error) {
	return s.persistRunWith(database, runID, true, func(run *indexRun, _ map[int64]*Memory) bool {
		mutate(run)
		return true
	})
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

// persistRunFields is persistRun for a change to the run's own fields only
// (state, progress, counts): its targets and issues stay shared with the
// published run, so mutate may read them and must not write them. The
// worker's per-memory progress step costs O(1) this way, not O(targets).
func (s *IndexService) persistRunFields(database, runID string, mutate func(*indexRun)) (indexRun, error) {
	return s.persistRunWith(database, runID, false, func(run *indexRun, _ map[int64]*Memory) bool {
		mutate(run)
		return true
	})
}

// persistRunIn is persistRun with the candidate snapshot's memories in view, so
// a mutation can read records under the same lock that saves the run.
func (s *IndexService) persistRunIn(database, runID string, mutate func(*indexRun, map[int64]*Memory)) (indexRun, error) {
	return s.persistRunIf(database, runID, func(run *indexRun, memories map[int64]*Memory) bool {
		mutate(run, memories)
		return true
	})
}

// persistRunIf is persistRunIn for a mutation that may find nothing to change:
// when mutate reports false, nothing is saved and the run is returned as read.
func (s *IndexService) persistRunIf(database, runID string, mutate func(*indexRun, map[int64]*Memory) bool) (indexRun, error) {
	return s.persistRunWith(database, runID, true, mutate)
}

// persistRunWith is the one run save under the Store lock. targets says
// whether mutate may write the run's targets and issues (they are copied
// first) or only its fields (they stay shared, engine_cow.go).
func (s *IndexService) persistRunWith(database, runID string, targets bool, mutate func(*indexRun, map[int64]*Memory) bool) (indexRun, error) {
	hold := s.store.lockFor("index_persist_run", database)
	defer hold.unlock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err != nil {
		return indexRun{}, err
	}
	original, ok := engine.IndexRuns[runID]
	if !ok {
		return indexRun{}, errors.New("index run unavailable")
	}
	c := s.store.shareLocked("index_persist_run", database, engine)
	run := original
	if targets {
		run, _ = c.run(runID)
	}
	if !mutate(&run, c.next.Memories) {
		return original, nil
	}
	run.Revision++
	c.indexRuns()[runID] = run
	s.store.engines[database] = c.next
	if _, err := s.store.saveStateLocked(database, frameKindIndexRun, engine, stateTouch{}); err != nil {
		delete(s.store.engines, database)
		return original, err
	}
	s.changed(database)
	return run, nil
}
