package palace

import (
	"context"
	"math"
)

// similarityScanSource derives one complete neighborhood without copying the
// cohort. The view remains held by the caller for the duration of the scan.
// Reciprocal evidence is computed against the same view and policy.
func similarityScanSource(ctx context.Context, view View, cohort VectorCohort, policy SimilarityPolicy, sourceID int64) ([]SimilarityRecord, map[int64]bool, error) {
	excluded, err := similarityAuthorityExcluded(ctx, view)
	if err != nil {
		return nil, nil, err
	}
	records, archived, err := similarityScanShaped(ctx, view, cohort, policy, sourceID, excluded)
	if err != nil || len(records) == 0 {
		return records, archived, err
	}
	for i := range records {
		if err := memoryContext(ctx); err != nil {
			return nil, nil, err
		}
		reverse, _, err := similarityScanShaped(ctx, view, cohort, policy, records[i].Target, excluded)
		if err != nil {
			return nil, nil, err
		}
		for _, candidate := range reverse {
			if candidate.Target == sourceID {
				records[i].Reciprocal = true
				break
			}
		}
	}
	if policy.RequireReciprocal {
		kept := records[:0]
		for _, record := range records {
			if record.Reciprocal {
				kept = append(kept, record)
			}
		}
		records = kept
	}
	return records, archived, nil
}

type similarityScanCandidate struct {
	record   SimilarityRecord
	archived bool
}

// similarityScanShaped mirrors ScanVectors followed by margin admission and
// reranking. Only TopK candidates are kept; ties favor the lower memory ID.
// Archived and authority-excluded memories (excluded) are skipped BEFORE
// ranking, as sources and as candidates, so they never take a top-K slot.
func similarityScanShaped(ctx context.Context, view View, cohort VectorCohort, policy SimilarityPolicy, sourceID int64, excluded map[int64]bool) ([]SimilarityRecord, map[int64]bool, error) {
	if err := memoryContext(ctx); err != nil {
		return nil, nil, err
	}
	var source []float32
	sourceArchived := false
	err := view.EachVector(ctx, cohort, func(id int64, vector []float32, archived bool) bool {
		if id == sourceID {
			source, sourceArchived = vector, archived
			return false
		}
		return true
	})
	if err != nil || source == nil || policy.TopK <= 0 || sourceArchived || excluded[sourceID] {
		return nil, nil, err
	}
	sourceNorm, err := similarityScanNorm(ctx, source)
	if err != nil || sourceNorm == 0 {
		return nil, nil, err
	}
	var candidates []similarityScanCandidate
	var scanErr error
	err = view.EachVector(ctx, cohort, func(id int64, vector []float32, archived bool) bool {
		if id == sourceID || len(vector) != len(source) || archived || excluded[id] {
			return true
		}
		var score float64
		score, scanErr = similarityScanCosine(ctx, source, vector, sourceNorm)
		if scanErr != nil {
			return false
		}
		if !similarityScanAdmits(score, policy) {
			return true
		}
		candidate := similarityScanCandidate{record: SimilarityRecord{Target: id, Score: score}, archived: archived}
		at := 0
		for at < len(candidates) && (candidates[at].record.Score > score ||
			(candidates[at].record.Score == score && candidates[at].record.Target < id)) {
			at++
		}
		if at >= policy.TopK {
			return true
		}
		if len(candidates) < policy.TopK {
			candidates = append(candidates, similarityScanCandidate{})
		}
		copy(candidates[at+1:], candidates[at:len(candidates)-1])
		candidates[at] = candidate
		return true
	})
	if err != nil {
		return nil, nil, err
	}
	if scanErr != nil {
		return nil, nil, scanErr
	}
	records := make([]SimilarityRecord, len(candidates))
	archived := make(map[int64]bool, len(candidates)+1)
	archived[sourceID] = sourceArchived
	for i, candidate := range candidates {
		records[i] = candidate.record
		archived[candidate.record.Target] = candidate.archived
	}
	records = ApplySimilarityMarginPolicy(records, policy)
	for i := range records {
		records[i].Rank = i + 1
	}
	return records, archived, memoryContext(ctx)
}

func similarityScanNorm(ctx context.Context, vector []float32) (float64, error) {
	var sum float64
	for i, value := range vector {
		if i%256 == 0 {
			if err := memoryContext(ctx); err != nil {
				return 0, err
			}
		}
		v := float64(value)
		sum += v * v
	}
	return math.Sqrt(sum), nil
}

func similarityScanCosine(ctx context.Context, source, target []float32, sourceNorm float64) (float64, error) {
	var norm, dot float64
	for i, value := range target {
		if i%256 == 0 {
			if err := memoryContext(ctx); err != nil {
				return 0, err
			}
		}
		v := float64(value)
		norm += v * v
		dot += float64(source[i]) * v
	}
	if norm == 0 {
		return 0, nil
	}
	return dot / (sourceNorm * math.Sqrt(norm)), nil
}
