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
func learnFirstProfileInCommit(ctx context.Context, candidate *snapshotData, in seam.PalaceEmbedRequest, profile seam.PalaceEmbeddingProfile) {
	runID, _ := ctx.Value(indexRunTraceKey{}).(string)
	run, ok := candidate.IndexRuns[runID]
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
	addRepairSizeTargets(&run, candidate.Memories)
	recomputeIndexCounts(&run)
	run.Revision++
	run.UpdatedAt = indexNow()
	candidate.IndexRuns[runID] = run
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
	if !mutate(&run, candidate.Memories) {
		return original, nil
	}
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
