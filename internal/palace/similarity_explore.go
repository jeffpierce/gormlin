package palace

// similarity_explore.go — Gormlin-native. Contract item 5 (Jeff 2026-12-01):
// "a caller's explicit lower min_score must work for exploration; the policy
// still governs automatic traversal". Before this, neighbors only filtered the
// projection's lists, which hold nothing under the policy threshold, so
// min_score -1 returned nothing extra. A non-zero min_score below the policy
// threshold, or include_archived, now answers from a direct scan of the
// source against the current View at that floor (top-K = max(policy top-K,
// limit)), and the reply says so (exploration, exploration_threshold). The
// projection, and every graph walk over it, is untouched by it. min_score 0
// stays the documented "unfiltered" default and reads the projection.

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *SimilarityService) neighborsExplore(ctx context.Context, unit *diag.Unit, in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	reply, err := s.neighbors(ctx, unit, in)
	if err != nil {
		return reply, err
	}
	if reply.Degradation != nil {
		// The state is being built in the background: the typed degraded reply
		// is the answer; no exploration scan or empty-list cause runs on it.
		return reply, nil
	}
	lower := in.MinScore != 0 && in.MinScore < reply.Policy.Threshold
	if !lower && !in.IncludeArchived {
		s.explainEmpty(ctx, &reply, in.MemoryID)
		return reply, nil
	}
	request := in
	for attempt := 0; attempt < 3; attempt++ {
		if reply.State == string(ProjectionEmpty) {
			request.Freshness = seam.PalaceSimilarityFreshnessCurrent
			if reply, err = s.neighbors(ctx, unit, request); err != nil {
				return reply, err
			}
		}
		view, err := s.store.AcquireView(ctx, in.Database)
		if err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		if view.Generation().Digest != reply.Generation.Digest {
			view.Release()
			request.Freshness = seam.PalaceSimilarityFreshnessCurrent
			if reply, err = s.neighbors(ctx, unit, request); err != nil {
				return reply, err
			}
			continue
		}
		stop := unit.Stage("exploration_scan")
		records, threshold, err := s.exploreScan(ctx, view, reply, in)
		stop()
		view.Release()
		if err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 20
		}
		reply.Total = len(records)
		if len(records) > limit {
			records = records[:limit]
		}
		reply.Records = similarityWireRecords(records)
		reply.Returned = len(reply.Records)
		reply.Exploration, reply.ExplorationThreshold = true, threshold
		s.explainEmpty(ctx, &reply, in.MemoryID)
		return reply, nil
	}
	return seam.PalaceSimilarityNeighborsReply{}, similarityRebuildStale()
}

func (s *SimilarityService) exploreScan(ctx context.Context, view View, reply seam.PalaceSimilarityNeighborsReply, in seam.PalaceSimilarityNeighborsRequest) ([]SimilarityRecord, float64, error) {
	cohort, err := s.projection.resolveCohort(ctx)
	if err != nil {
		return nil, 0, err
	}
	policy := SimilarityPolicy{Threshold: reply.Policy.Threshold, TopK: reply.Policy.TopK}
	if in.MinScore != 0 && in.MinScore < policy.Threshold {
		policy.Threshold = in.MinScore
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > policy.TopK {
		policy.TopK = limit
	}
	corpus, err := newSimilarityCorpus(ctx, view, cohort, in.IncludeArchived)
	if err != nil {
		return nil, 0, err
	}
	i, ok := corpus.index[in.MemoryID]
	if !ok {
		return nil, policy.Threshold, nil
	}
	records, err := corpus.shape(ctx, i, policy)
	if err != nil {
		return nil, 0, err
	}
	// Reciprocal means "the target's projection list names the source".
	derived := s.projection.derivedAt(ctx, view)
	kept := records[:0]
	for _, record := range records {
		for _, reverse := range derived.out(record.Target) {
			if reverse.Target == in.MemoryID {
				record.Reciprocal = true
				break
			}
		}
		if record.Score < in.MinScore || (in.ReciprocalOnly && !record.Reciprocal) {
			continue
		}
		kept = append(kept, record)
	}
	return kept, policy.Threshold, nil
}

func similarityWireRecords(records []SimilarityRecord) []seam.PalaceSimilarityRecord {
	wire := make([]seam.PalaceSimilarityRecord, 0, len(records))
	for _, record := range records {
		wire = append(wire, seam.PalaceSimilarityRecord{TargetID: record.Target, Score: record.Score, Rank: record.Rank,
			Reciprocal: record.Reciprocal, Margin: record.Margin, Band: similarityBand(record.Score)})
	}
	return wire
}
