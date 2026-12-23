package palace

// Provenance: ported from the earlier implementation (2026-09-21). Named split of
// recall_page.go at a function boundary for the 300-line bound: the
// cross-database global merge and its page shaping. recall.go carries this
// file's divergence list; the one that belongs here is repeated below.
//
// Adaptation at the type seam: []*Engine becomes a ViewSet of explicitly named
// databases and recallManySyntheticMemory is dropped — an arm candidate here carries
// an ID, not a *Memory, so a cross-database call only has to remap IDs onto the
// synthetic identity space global fusion needs.
//
// Authority and graph work run per pinned database after the global gate;
// surviving flat results retain their global score, rank and ordering.

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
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
	locals []recallLocal, vector []float32, profile seam.PalaceEmbeddingProfile) (seam.PalaceRecallPage, error) {
	page := seam.PalaceRecallPage{
		Scope:           seam.PalaceRecallScopeMulti,
		ScopeWarning:    RecallScopeWarningMulti,
		SearchMethod:    recallSearchMethod(normalized.Query, vector),
		AuthorityIntent: string(normalized.Intent), AuthorityIntentWarning: normalized.IntentWarning,
		Profile:    profile,
		ObservedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Results:    []seam.PalaceRecallItem{},
	}
	for _, gen := range views.Generations() {
		page.Generations = append(page.Generations, seam.PalaceRecallGeneration{Database: gen.Database,
			Sequence: gen.Sequence, Digest: gen.Digest})
	}
	emptyCohorts := 0
	for _, local := range locals {
		page.Coverage = append(page.Coverage, local.coverage)
		if local.degradation != nil {
			if local.degradation.Mode == RetrievalModeDegradedEmptyCohort {
				emptyCohorts++
			}
			page.Degradation = local.coverage.Degradation
		}
	}
	if emptyCohorts > 0 && emptyCohorts < len(locals) {
		page.Degradation = &seam.PalaceRecallDegradation{Mode: seam.PalaceRecallDegradedPartialCohort,
			Arms: []string{RetrievalArmBM25F, RetrievalArmExactAnchor, seam.PalaceRecallArmDense}}
	}

	synthetic, bySynthetic := recallSyntheticIDs(locals)
	arms := recallGlobalArms(locals, synthetic, recallArmLimit(normalized.Limit))
	fused := FuseRRF(arms)
	gate := GateFusedCandidates(fused)
	log := s.stageLog(op, "", Generation{})
	log.Debug("recall_fuse", "k", RRFK, "fused", len(fused), "top_rank", recallTopRank(fused))
	recordRecallGate(diag.UnitFrom(ctx), gate)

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
		for i := range locals {
			if locals[i].database == key.database {
				candidate = recallLocalCandidate(candidate, key.id)
				locals[i].accepted = append(locals[i].accepted, candidate)
				break
			}
		}
	}
	for i := range locals {
		local := &locals[i]
		if err := s.applyAuthority(ctx, local, s.stageLog(op, local.database, local.view.Generation())); err != nil {
			return seam.PalaceRecallPage{}, err
		}
		s.applyExpansion(ctx, local, normalized, recallCohort(profile), vector, s.stageLog(op, local.database, local.view.Generation()))
		if err := ctx.Err(); err != nil {
			return seam.PalaceRecallPage{}, err
		}
	}
	for _, candidate := range accepted {
		key, ok := bySynthetic[candidate.ID]
		if !ok {
			continue
		}
		local, survivor, present := recallManySurvivor(locals, key)
		if !present {
			continue
		}
		item := seam.PalaceRecallItem{Memory: recallSummary(s.source, local.pool[key.id]),
			Database: key.database, Score: survivor.FusionScore, Rank: survivor.Rank,
			Scope: seam.PalaceRecallScopeMulti, ScopeWarning: RecallScopeWarningMulti,
			GateReasonCode: seam.PalaceRecallGate(reasons[candidate.ID]), Evidence: recallEvidence(survivor.Trace)}
		if raw := local.authorityOut.Bundles[key.id]; len(raw) > 0 {
			item.AuthorityBundle = json.RawMessage(raw)
		}
		page.Results = append(page.Results, item)
	}
	contexts, err := s.manyGraphContexts(ctx, normalized, locals, page.Results)
	if err != nil {
		return seam.PalaceRecallPage{}, err
	}
	if len(contexts) > 0 {
		page.GraphContext, err = json.Marshal(contexts)
		if err != nil {
			return seam.PalaceRecallPage{}, err
		}
	}
	lastRank := 0
	for _, item := range page.Results {
		if item.Rank > lastRank {
			lastRank = item.Rank
		}
	}
	for _, local := range locals {
		for _, item := range s.expandedItems(local, nil) {
			item.Scope, item.ScopeWarning = seam.PalaceRecallScopeMulti, RecallScopeWarningMulti
			lastRank++
			item.Rank = lastRank
			page.Results = append(page.Results, item)
		}
	}
	page.GraphBundles, err = recallGraphBundles(locals...)
	if err != nil {
		return seam.PalaceRecallPage{}, err
	}
	page.Count = len(page.Results)
	return page, ctx.Err()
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
func recallGlobalArms(locals []recallLocal, synthetic map[recallGlobalKey]int64, armLimit int) FusionArms {
	arms := FusionArms{}
	for _, local := range locals {
		for _, candidate := range local.lexical {
			candidate.ID = synthetic[recallGlobalKey{database: local.database, id: candidate.ID}]
			arms.Lexical = append(arms.Lexical, candidate)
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
	created := map[int64]time.Time{}
	for _, local := range locals {
		for id, memory := range local.pool {
			created[synthetic[recallGlobalKey{database: local.database, id: id}]] = memory.CreatedAt
		}
	}
	arms.Anchor = rankAnchorMatches(recallGlobalAnchorMatches(locals, synthetic), armLimit*len(locals),
		func(id int64) time.Time { return created[id] })
	return arms
}

// recallGlobalAnchorMatches joins every database's holders of one name, so the
// name is as common as it is in all of them together. Names keep query order.
func recallGlobalAnchorMatches(locals []recallLocal, synthetic map[recallGlobalKey]int64) []anchorMatch {
	var joined []anchorMatch
	at := map[anchorIdentity]int{}
	for _, local := range locals {
		for _, match := range local.anchor {
			i, seen := at[match.name]
			if !seen {
				i = len(joined)
				at[match.name] = i
				joined = append(joined, anchorMatch{name: match.name, place: match.place})
			}
			for _, id := range match.ids {
				joined[i].ids = append(joined[i].ids, synthetic[recallGlobalKey{database: local.database, id: id}])
			}
		}
	}
	sort.Slice(joined, func(i, j int) bool { return joined[i].place < joined[j].place })
	return joined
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
