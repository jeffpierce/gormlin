package palace

// similarity_pending.go — Gormlin-native (Prime ruling R2, 2026-12-01). An
// empty neighbor list is never silent. When a memory has no list, a neighbors
// read and graph context say why: its vector is still pending (embedding
// queued, or failed and waiting for its retry), it is archived, an active
// supersedes/duplicate_of claim excludes it, or its vector simply has no
// neighbor above the policy threshold.

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	similarityCauseVectorPending  = "vector_pending"
	similarityCauseVectorUnusable = "vector_unusable"
	similarityCauseArchived       = "memory_archived"
	similarityCauseExcluded       = "memory_authority_excluded"
	similarityCauseMissing        = "memory_missing"
	similarityCauseNoNeighbors    = "no_neighbors_above_threshold"
	similarityStatePending        = "pending"
)

// similarityMemoryCauses explains, per id, why a memory holds no neighbor list
// at view; "" means it has a usable vector in cohort. One edge scan and one
// vector scan, run only for memories whose list came back empty.
func similarityMemoryCauses(ctx context.Context, view View, cohort VectorCohort, ids []int64) (map[int64]string, error) {
	causes := make(map[int64]string, len(ids))
	need := make(map[int64]bool)
	for _, id := range ids {
		memory, ok := view.Memory(id)
		switch {
		case !ok:
			causes[id] = similarityCauseMissing
		case memory.IsArchived:
			causes[id] = similarityCauseArchived
		default:
			need[id] = true
		}
	}
	if len(need) == 0 {
		return causes, nil
	}
	excluded, err := similarityAuthorityExcluded(ctx, view)
	if err != nil {
		return nil, err
	}
	for id := range need {
		if excluded[id] {
			causes[id] = similarityCauseExcluded
			delete(need, id)
		}
	}
	if len(need) == 0 {
		return causes, nil
	}
	usable := make(map[int64]bool, len(need))
	err = view.EachVector(ctx, cohort, func(id int64, vector []float32, _ bool) bool {
		if need[id] {
			usable[id] = false
			for _, v := range vector {
				if v != 0 {
					usable[id] = true
					break
				}
			}
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	for id := range need {
		ok, present := usable[id]
		switch {
		case !present:
			causes[id] = similarityCauseVectorPending
		case !ok:
			causes[id] = similarityCauseVectorUnusable
		default:
			causes[id] = ""
		}
	}
	return causes, nil
}

// seedState is graph context's similarity_state: the derived state, or
// "vector_pending" naming every live seed that has no usable vector yet.
func (d *similarityDerived) seedState(ctx context.Context, view View, seeds []int64) (string, []int64) {
	if d == nil {
		return "", nil
	}
	if d.state != similarityDerivedReady {
		return d.state, nil
	}
	var lonely []int64
	for _, id := range seeds {
		if len(d.out(id)) == 0 && len(d.in(id)) == 0 {
			lonely = append(lonely, id)
		}
	}
	if len(lonely) == 0 {
		return d.state, nil
	}
	causes, err := similarityMemoryCauses(ctx, view, d.cohort, lonely)
	if err != nil {
		return similarityErrorCause(err), nil
	}
	var pending []int64
	for _, id := range lonely {
		if causes[id] == similarityCauseVectorPending || causes[id] == similarityCauseVectorUnusable {
			pending = append(pending, id)
		}
	}
	if len(pending) > 0 {
		return similarityCauseVectorPending, pending
	}
	return d.state, nil
}

// explainEmpty gives an empty neighbors reply its cause, and for a memory
// whose vector is pending the state "pending" plus its embedding job.
func (s *SimilarityService) explainEmpty(ctx context.Context, reply *seam.PalaceSimilarityNeighborsReply, memoryID int64) {
	if len(reply.Records) > 0 || reply.State == string(ProjectionEmpty) || reply.Total > 0 {
		return
	}
	started := time.Now()
	view, err := s.store.AcquireView(ctx, reply.Database)
	if err != nil {
		reply.Cause = similarityErrorCause(err)
		return
	}
	defer view.Release()
	cohort, err := s.projection.resolveCohort(ctx)
	if err != nil {
		reply.Cause = similarityErrorCause(err)
		return
	}
	causes, err := similarityMemoryCauses(ctx, view, cohort, []int64{memoryID})
	if err != nil {
		reply.Cause = similarityErrorCause(err)
		return
	}
	reply.Cause = causes[memoryID]
	if reply.Cause == "" {
		reply.Cause = similarityCauseNoNeighbors
	}
	if reply.Cause == similarityCauseVectorPending || reply.Cause == similarityCauseVectorUnusable {
		reply.State = similarityStatePending
		reply.EmbeddingState, reply.EmbeddingCause = s.store.autoEmbedJobState(reply.Database, memoryID)
	}
	if s.projection != nil {
		s.projection.diagnostic("debug", "neighbors_empty", reply.Database, view.Generation(), started, reply.State, reply.Cause,
			"memory_id", memoryID, "embedding_state", reply.EmbeddingState, "embedding_cause", reply.EmbeddingCause)
	}
}

// autoEmbedJobState is the memory's automatic embedding job as saved.
func (s *Store) autoEmbedJobState(database string, id int64) (string, string) {
	if s == nil {
		return "", ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.readExistingEngineLocked(database)
	if err != nil {
		return "unreadable", "snapshot_unavailable"
	}
	job, ok := engine.AutoEmbeds[id]
	if !ok {
		return "not_queued", ""
	}
	return job.State, job.Cause
}
