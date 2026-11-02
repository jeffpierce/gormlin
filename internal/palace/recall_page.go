package palace

// Provenance: ported from gormlin-app internal/palace/engine_recall_v2_wire.go
// (the RecallResult shaping and graphContextForSeeds) and
// internal/palace/recall_many.go (the global merge) at commit
// db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21). Named split of
// recall.go at a function boundary for the 300-line bound: stage 9 and the
// bounded page shaping for both entry points.
//
// Adaptation at the type seam: RecallSingleResult/RecallManyResult and their
// *Memory-carrying items become seam.PalaceRecallPage and
// seam.PalaceRecallItem, so no Memory, vector or View crosses out of
// internal/palace — only the bounded summary palace_memory.go already defines.
// The quarry's recallManySyntheticMemory copy is dropped: a W candidate carries
// an ID, not a *Memory, so a cross-database call only has to remap IDs.
//
// divergences beyond recall.go's list:
//   - the cross-database global merge is the named split recall_page_many.go,
//     which records its own stage-7/stage-8 divergence.
//   - the page reports no missing or incompatible cohort counts:
//     seam.PalaceRecallPage has no field for them. The contract asks for the
//     counts palace-index-coverage.v1.md defines, read from that projection;
//     recorded as a request to the seam file's owner rather than smuggled into
//     another field.

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func recallSummary(source ProjectionSource, memory Memory) seam.PalaceMemorySummary {
	return seam.PalaceMemorySummary{ID: memory.ID, Subject: memory.Subject, MemoryType: memory.MemoryType,
		UpdatedAt: memory.UpdatedAt.UTC().Format(time.RFC3339Nano), Archived: memory.IsArchived,
		Foundational: memory.Foundational, WrittenBy: writtenByFor(source, memoryWriter(memory))}
}

// recallEvidence copies the per-arm evidence a fused candidate carried. It is
// diagnostic detail only: nothing here participated in ordering, and no vector
// component is ever included.
func recallEvidence(trace *FusionTrace) *seam.PalaceRecallEvidence {
	if trace == nil {
		return nil
	}
	evidence := seam.PalaceRecallEvidence{AnchorKind: string(trace.AnchorKind)}
	if trace.BM25F != nil {
		evidence.BM25FScore = trace.BM25FScore
		evidence.BM25FMatchedFields = append([]string(nil), trace.BM25FMatchedFields...)
	}
	if trace.Dense != nil {
		evidence.DenseRawCosine = trace.DenseRawCosine
		evidence.DenseCohort = trace.DenseCohort.Model
	}
	return &evidence
}

func recallReasonByID(decisions []RelevanceGateDecision) map[int64]string {
	reasons := make(map[int64]string, len(decisions))
	for _, decision := range decisions {
		reasons[decision.ID] = decision.ReasonCode
	}
	return reasons
}

// singlePage shapes the single-database page, then runs stage 9 when the caller
// asked for graph context.
func (s *RecallService) singlePage(ctx context.Context, view View, normalized recallNormalized,
	local recallLocal, profile seam.PalaceEmbeddingProfile) seam.PalaceRecallPage {
	gen := view.Generation()
	page := seam.PalaceRecallPage{
		Scope:           seam.PalaceRecallScopeSingle,
		ScopeWarning:    RecallScopeWarningSingle,
		SearchMethod:    local.searchMethod,
		GateReasonCode:  seam.PalaceRecallGate(local.gate.ReasonCode),
		AuthorityIntent: string(local.intent),
		Profile:         profile,
		Generations: []seam.PalaceRecallGeneration{{Database: local.database,
			Sequence: gen.Sequence, Digest: gen.Digest}},
		ObservedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if local.degradation != nil {
		page.Degradation = &seam.PalaceRecallDegradation{Mode: local.degradation.Mode,
			Arms: append([]string(nil), local.degradation.Arms...)}
	}
	reasons := recallReasonByID(local.gate.Decisions)
	bundles := local.authorityOut.Bundles
	page.Results = make([]seam.PalaceRecallItem, 0, len(local.accepted)+len(local.expanded))
	for _, candidate := range local.accepted {
		memory, ok := local.pool[candidate.ID]
		if !ok {
			continue
		}
		item := seam.PalaceRecallItem{Memory: recallSummary(s.source, memory), Database: local.database,
			Score: candidate.FusionScore, Rank: candidate.Rank, Scope: seam.PalaceRecallScopeSingle,
			ScopeWarning: RecallScopeWarningSingle, GateReasonCode: seam.PalaceRecallGate(reasons[candidate.ID]),
			Evidence: recallEvidence(candidate.Trace)}
		if raw, present := bundles[candidate.ID]; present && len(raw) > 0 {
			item.AuthorityBundle = json.RawMessage(raw)
		}
		page.Results = append(page.Results, item)
	}
	page.Results = append(page.Results, s.expandedItems(local, reasons)...)
	page.Count = len(page.Results)
	page.GraphContext = s.graphContext(ctx, view, normalized, page.Results)
	return page
}

// expandedItems appends stage 8's additive neighbours. They are appended after
// the flat-plus-authority prefix and never reorder it; each carries its own
// walk provenance in the seam's opaque GraphExpansion slot.
func (s *RecallService) expandedItems(local recallLocal, reasons map[int64]string) []seam.PalaceRecallItem {
	if len(local.expanded) == 0 {
		return nil
	}
	items := make([]seam.PalaceRecallItem, 0, len(local.expanded))
	rank := len(local.accepted)
	for _, expanded := range local.expanded {
		memory, ok := local.pool[expanded.ID]
		if !ok {
			continue
		}
		rank++
		item := seam.PalaceRecallItem{Memory: recallSummary(s.source, memory), Database: local.database,
			Score: expanded.Score, Rank: rank, Scope: seam.PalaceRecallScopeSingle,
			ScopeWarning: RecallScopeWarningSingle, GateReasonCode: seam.PalaceRecallGate(reasons[expanded.ID]),
			Evidence: recallEvidence(expanded.Trace)}
		detail := map[string]any{"origin": string(expanded.Origin), "distance": expanded.Distance,
			"distance_penalty": expanded.DistancePenalty, "query_score": expanded.QueryScore,
			"receipts": len(expanded.Receipts)}
		if raw, err := json.Marshal(detail); err == nil {
			item.GraphExpansion = json.RawMessage(raw)
		}
		items = append(items, item)
	}
	return items
}

// graphContext is stage 9: the neighbourhood from the top GraphTopN
// post-authority results, default 5, at depth 1 in mode summary, capped by
// palace-crosslink.v1.md's own node cap inside BuildGraphContext. A failure
// leaves the page's context absent rather than failing the recall.
func (s *RecallService) graphContext(ctx context.Context, view View, normalized recallNormalized,
	results []seam.PalaceRecallItem) json.RawMessage {
	if !normalized.Opts.GraphContext || len(results) == 0 {
		return nil
	}
	topN := normalized.Opts.GraphTopN
	if topN <= 0 {
		topN = 5
	}
	if topN > len(results) {
		topN = len(results)
	}
	seeds := make([]int64, 0, topN)
	for _, item := range results[:topN] {
		seeds = append(seeds, item.Memory.ID)
	}
	built, err := BuildGraphContext(ctx, view, seeds, 1, "summary")
	if err != nil || built == nil {
		return nil
	}
	raw, err := json.Marshal(built)
	if err != nil {
		return nil
	}
	return raw
}

// doneLog is the contract's recall_done line: the one line an operator can
// always find for a call, present whether the call completed, refused or
// failed.
func (s *RecallService) doneLog(op, database string, started time.Time, count int,
	method, reason, outcome, cause string) {
	s.log.Debug("recall_done", "module", string(seam.ModulePalaceRecall), "op", op, "db", database,
		"count", count, "search_method", method, "reason", reason,
		"duration_ms", time.Since(started).Milliseconds(), "outcome", outcome, "cause", cause)
}
