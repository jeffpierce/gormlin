package palace

// Provenance: ported from gormlin-app internal/palace/recall_many.go at commit
// db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21). Named split of
// recall_page.go at a function boundary for the 300-line bound: the
// cross-database global merge and its page shaping. recall.go carries this
// file's divergence list; the one that belongs here is repeated below.
//
// Adaptation at the type seam: []*Engine becomes a ViewSet of explicitly named
// databases and recallManySyntheticMemory is dropped — a W arm candidate carries
// an ID, not a *Memory, so a cross-database call only has to remap IDs onto the
// synthetic identity space global fusion needs.
//
// divergence: a multi-database call runs stages 0 through 6 and stops, exactly
// as the quarry's RecallMany does: it has no authority stage and no graph
// expansion. Stage 7 reads one database's claims snapshot and stage 8 walks one
// database's graph from its own seeds, so composing either across a globally
// fused page is a decision no contract makes. Recorded as a request for a
// ruling rather than invented here.

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recallGlobalKey identifies one record inside a cross-database call: a memory
// ID is unique only inside one database.
type recallGlobalKey struct {
	database string
	id       int64
}

// manyPage owns the global merge and the gate for a cross-database call. Local
// winners are never elected: every database's arm candidates enter the global
// pools before fusion, each arm re-ranked globally by the value that is
// comparable across databases — reciprocal rank for the corpus-relative lexical
// and anchor arms, raw cosine for the one shared vector space.
func (s *RecallService) manyPage(ctx context.Context, op string, views ViewSet, normalized recallNormalized,
	locals []recallLocal, vector []float32, profile seam.PalaceEmbeddingProfile) seam.PalaceRecallPage {
	page := seam.PalaceRecallPage{
		Scope:           seam.PalaceRecallScopeMulti,
		ScopeWarning:    RecallScopeWarningMulti,
		SearchMethod:    recallSearchMethod(normalized.Query, vector),
		AuthorityIntent: string(s.intent),
		Profile:         profile,
		ObservedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		Results:         []seam.PalaceRecallItem{},
	}
	for _, gen := range views.Generations() {
		page.Generations = append(page.Generations, seam.PalaceRecallGeneration{Database: gen.Database,
			Sequence: gen.Sequence, Digest: gen.Digest})
	}
	for _, local := range locals {
		if local.degradation != nil {
			page.Degradation = &seam.PalaceRecallDegradation{Mode: local.degradation.Mode,
				Arms: append([]string(nil), local.degradation.Arms...)}
			break
		}
	}

	synthetic, bySynthetic := recallSyntheticIDs(locals)
	if len(synthetic) == 0 {
		page.GateReasonCode = seam.PalaceRecallGate(RelevanceReasonRejectedEmpty)
		return page
	}
	arms := recallGlobalArms(locals, synthetic)
	fused := FuseRRF(arms)
	gate := GateFusedCandidates(fused)
	log := s.stageLog(op, "", Generation{})
	log.Debug("recall_fuse", "k", RRFK, "fused", len(fused), "top_rank", recallTopRank(fused))
	s.gateLog(log, gate)

	page.GateReasonCode = seam.PalaceRecallGate(gate.ReasonCode)
	accepted := gate.Candidates
	if len(accepted) > normalized.Limit {
		accepted = accepted[:normalized.Limit]
	}
	reasons := recallReasonByID(gate.Decisions)
	for _, candidate := range accepted {
		key, ok := bySynthetic[candidate.ID]
		if !ok {
			continue
		}
		memory, present := recallMemoryFor(locals, key)
		if !present {
			continue
		}
		page.Results = append(page.Results, seam.PalaceRecallItem{Memory: recallSummary(s.source, memory),
			Database: key.database, Score: candidate.FusionScore, Rank: candidate.Rank,
			Scope: seam.PalaceRecallScopeMulti, ScopeWarning: RecallScopeWarningMulti,
			GateReasonCode: seam.PalaceRecallGate(reasons[candidate.ID]), Evidence: recallEvidence(candidate.Trace)})
	}
	page.Count = len(page.Results)
	return page
}

// recallSyntheticIDs assigns one stable synthetic ID per (database, memory)
// pair, ordered by database then memory ID so two identical calls fuse
// identically.
func recallSyntheticIDs(locals []recallLocal) (map[recallGlobalKey]int64, map[int64]recallGlobalKey) {
	keys := make([]recallGlobalKey, 0)
	for _, local := range locals {
		for id := range local.pool {
			keys = append(keys, recallGlobalKey{database: local.database, id: id})
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].database != keys[j].database {
			return keys[i].database < keys[j].database
		}
		return keys[i].id < keys[j].id
	})
	synthetic := make(map[recallGlobalKey]int64, len(keys))
	bySynthetic := make(map[int64]recallGlobalKey, len(keys))
	for i, key := range keys {
		id := int64(i + 1)
		synthetic[key] = id
		bySynthetic[id] = key
	}
	return synthetic, bySynthetic
}

// recallGlobalArms re-ranks each arm across databases and remaps every
// candidate onto its synthetic ID.
func recallGlobalArms(locals []recallLocal, synthetic map[recallGlobalKey]int64) FusionArms {
	arms := FusionArms{}
	for _, local := range locals {
		for _, candidate := range local.lexical {
			candidate.ID = synthetic[recallGlobalKey{database: local.database, id: candidate.ID}]
			arms.Lexical = append(arms.Lexical, candidate)
		}
		for _, candidate := range local.anchor {
			candidate.ID = synthetic[recallGlobalKey{database: local.database, id: candidate.ID}]
			arms.Anchor = append(arms.Anchor, candidate)
		}
		for _, candidate := range local.dense.Candidates {
			candidate.ID = synthetic[recallGlobalKey{database: local.database, id: candidate.ID}]
			arms.Dense.Candidates = append(arms.Dense.Candidates, candidate)
		}
	}
	sort.SliceStable(arms.Lexical, func(i, j int) bool {
		if arms.Lexical[i].Rank != arms.Lexical[j].Rank {
			return arms.Lexical[i].Rank < arms.Lexical[j].Rank
		}
		return arms.Lexical[i].ID < arms.Lexical[j].ID
	})
	sort.SliceStable(arms.Anchor, func(i, j int) bool {
		if arms.Anchor[i].Rank != arms.Anchor[j].Rank {
			return arms.Anchor[i].Rank < arms.Anchor[j].Rank
		}
		return arms.Anchor[i].ID < arms.Anchor[j].ID
	})
	sort.SliceStable(arms.Dense.Candidates, func(i, j int) bool {
		left, right := arms.Dense.Candidates[i], arms.Dense.Candidates[j]
		if left.RawCosine != right.RawCosine {
			return left.RawCosine > right.RawCosine
		}
		return left.ID < right.ID
	})
	for i := range arms.Lexical {
		arms.Lexical[i].Rank = i + 1
	}
	for i := range arms.Anchor {
		arms.Anchor[i].Rank = i + 1
	}
	return arms
}

func recallMemoryFor(locals []recallLocal, key recallGlobalKey) (Memory, bool) {
	for _, local := range locals {
		if local.database != key.database {
			continue
		}
		memory, ok := local.pool[key.id]
		return memory, ok
	}
	return Memory{}, false
}
