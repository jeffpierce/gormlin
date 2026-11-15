package palace

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Global fusion uses synthetic IDs. Authority and graph stages are scoped to
// one database, so restore the real ID in both the candidate and its evidence.
func recallLocalCandidate(candidate FusedCandidate, id int64) FusedCandidate {
	candidate.ID = id
	if candidate.Trace == nil {
		return candidate
	}
	trace := *candidate.Trace
	if trace.BM25F != nil {
		value := *trace.BM25F
		value.ID = id
		trace.BM25F = &value
	}
	if trace.Anchor != nil {
		value := *trace.Anchor
		value.ID = id
		trace.Anchor = &value
	}
	if trace.Dense != nil {
		value := *trace.Dense
		value.ID = id
		trace.Dense = &value
	}
	candidate.Trace = &trace
	return candidate
}

func recallManySurvivor(locals []recallLocal, key recallGlobalKey) (recallLocal, FusedCandidate, bool) {
	for _, local := range locals {
		if local.database != key.database {
			continue
		}
		for _, candidate := range local.accepted {
			if candidate.ID == key.id {
				return local, candidate, true
			}
		}
		break
	}
	return recallLocal{}, FusedCandidate{}, false
}

// TopN is global, then the chosen seeds are partitioned onto their own pinned
// database views. Each context reply names the database and generation.
func (s *RecallService) manyGraphContexts(ctx context.Context, normalized recallNormalized, locals []recallLocal,
	results []seam.PalaceRecallItem) ([]json.RawMessage, error) {
	if !normalized.Opts.GraphContext || len(results) == 0 {
		return nil, nil
	}
	top := normalized.Opts.GraphTopN
	if top <= 0 {
		top = 5
	}
	if top > len(results) {
		top = len(results)
	}
	var out []json.RawMessage
	for _, local := range locals {
		var seeds []seam.PalaceRecallItem
		for _, item := range results[:top] {
			if item.Database == local.database {
				seeds = append(seeds, item)
			}
		}
		if len(seeds) == 0 {
			continue
		}
		raw, err := s.graphContext(ctx, local.view, normalized, seeds)
		if err != nil {
			return nil, err
		}
		if len(raw) > 0 {
			out = append(out, raw)
		}
	}
	return out, nil
}
