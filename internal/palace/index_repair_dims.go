package palace

// index_repair_dims.go — how an index run learns what the configured model
// returns now, and what that changes about the run.
//
// Nothing asks the embedder for a model's dimensions (no /api/tags, no
// /api/show, no probe request; jeff 2026-11-27 14:58). A run starts with
// dimensions 0, meaning "not yet known", and its first real embedding fills
// them in. From then on:
//
//   - a later embedding of a different size fails that item with
//     embedding_dimensions_changed instead of being stored as a success
//     (embedding_http.go), and
//   - a repair run adds the configured model's stored vectors whose size
//     differs from the learned one: they are invisible to the search gate
//     (embeddingCompatible), so repair is the only thing that brings them back.

import (
	"errors"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// embeddingDimensionsChanged is the typed cause of an embedding whose size is
// not the size this run already recorded for the configured model.
func embeddingDimensionsChanged(want, got int) error {
	return memoryError(seam.CodeProviderRejected, seam.PhaseProvider, seam.RetryCauseDependent,
		fmt.Sprintf("The embedding has %d dimensions; this index run's earlier embeddings had %d. Nothing was saved for this memory.", got, want),
		"embedding_dimensions_changed")
}

// sameModelVector reports a stored, valid vector made by the configured model
// under the current input scheme: the vectors whose dimensions are the open
// question for a repair run.
func sameModelVector(memory Memory, profile seam.PalaceEmbeddingProfile) bool {
	return validEmbeddingVector(memory.Vector) && sameEmbeddingModel(memory.EmbedModel, profile.Model) &&
		memory.EmbedModelVersion == profile.InputScheme
}

// addRepairDimensionProbe gives a repair run with no other target one target to
// learn the model's dimensions from, but only when the configured model's
// stored vectors in scope already disagree on their size: then at least one
// group is a repair target, and only a real embedding can say which. A scope
// whose vectors all share one size costs no embedding.
func addRepairDimensionProbe(run *indexRun, engine *snapshotData, profile seam.PalaceEmbeddingProfile) {
	if run.Mode != "repair" || len(run.Targets) != 0 || engine == nil {
		return
	}
	if probe := repairProbeCandidate(*run, engine.Memories, profile); probe != nil {
		run.Targets[probe.ID] = indexTarget{MemoryID: probe.ID, UpdatedAt: probe.UpdatedAt.UTC().Format(timeRFC3339Nano)}
		recomputeIndexCounts(run)
	}
}

// repairProbeCandidate is the lowest-ID in-scope vector of the configured model
// that the run does not target yet, or nil when the model's vectors in scope
// all share one size (the no-embedding ruling above) or none is left.
func repairProbeCandidate(run indexRun, memories map[int64]*Memory, profile seam.PalaceEmbeddingProfile) *Memory {
	sizes := map[int]bool{}
	var probe *Memory
	for id, memory := range memories {
		if memory == nil || !archiveIndexMatch(*memory, run.Archive) || !sameModelVector(*memory, profile) {
			continue
		}
		sizes[len(memory.Vector)] = true
		if _, targeted := run.Targets[id]; !targeted && (probe == nil || memory.ID < probe.ID) {
			probe = memory
		}
	}
	if len(sizes) < 2 {
		return nil
	}
	return probe
}

// addNextRepairProbe runs after a repair item fails while the run still does
// not know the model's dimensions: the failed row keeps its failure, and the
// next candidate becomes a target so a later row can teach the run its size.
// Each failure adds at most one probe, so a scope of rows the embedder refuses
// costs one attempt per row, never a loop. It returns the added ID, or 0.
func (s *IndexService) addNextRepairProbe(database, runID string) (int64, error) {
	var added int64
	_, err := s.persistRunIn(database, runID, func(run *indexRun, memories map[int64]*Memory) {
		if run.Mode != "repair" || run.Profile.Dimensions != 0 {
			return
		}
		if probe := repairProbeCandidate(*run, memories, run.Profile); probe != nil {
			added = probe.ID
			run.Targets[probe.ID] = indexTarget{MemoryID: probe.ID, UpdatedAt: probe.UpdatedAt.UTC().Format(timeRFC3339Nano)}
			run.UpdatedAt = indexNow()
			recomputeIndexCounts(run)
		}
	})
	return added, err
}

// learnRunProfile records the profile of the run's first real embedding and,
// for a repair run, adds every in-scope vector from the configured model whose
// size differs from it, in the same save: a run interrupted after learning
// never loses the targets that learning implied. It returns the added IDs in
// ascending order for the worker's queue.
func (s *IndexService) learnRunProfile(database, runID string, profile seam.PalaceEmbeddingProfile) (indexRun, []int64, error) {
	var added []int64
	run, err := s.persistRunIn(database, runID, func(run *indexRun, memories map[int64]*Memory) {
		run.Profile, run.UpdatedAt = profile, indexNow()
		if run.Mode != "repair" || profile.Dimensions < 1 {
			return
		}
		for id, memory := range memories {
			if _, targeted := run.Targets[id]; targeted || memory == nil || !archiveIndexMatch(*memory, run.Archive) ||
				!sameModelVector(*memory, profile) || len(memory.Vector) == profile.Dimensions {
				continue
			}
			run.Targets[id] = indexTarget{MemoryID: id, UpdatedAt: memory.UpdatedAt.UTC().Format(timeRFC3339Nano)}
			added = append(added, id)
		}
		recomputeIndexCounts(run)
	})
	if err != nil {
		return run, nil, err
	}
	sort.Slice(added, func(i, j int) bool { return added[i] < added[j] })
	return run, added, nil
}

// persistRunIn is persistRun with the candidate snapshot's memories in view, so
// a mutation can read records under the same lock that saves the run.
func (s *IndexService) persistRunIn(database, runID string, mutate func(*indexRun, map[int64]*Memory)) (indexRun, error) {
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
	mutate(&run, candidate.Memories)
	run.Revision++
	candidate.IndexRuns[runID] = run
	s.store.engines[database] = candidate
	if err := s.store.saveSnapshotLocked(database); err != nil {
		delete(s.store.engines, database)
		return original, err
	}
	s.changed(database)
	return run, nil
}
