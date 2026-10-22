package palace

// Provenance: ported from gormlin-app internal/palace/graph_stage.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-recall.v1.md, stage 8: "graph expansion,
// kill-gated off by default ... walks from the top seeds under bounded
// fanout 8, 64 visited nodes and a 4096-token pack budget, drops excluded
// nodes and IDs already in the flat prefix, applies the soft-relevance gate,
// and admits a neighbour only with a path receipt that validates both at
// admission and at packing. Reranking preserves the seed prefix order. The
// stage is additive... Any walk, receipt or packing failure logs a cause and
// returns that prefix unchanged."
// contracts/catalog/palace-port-manifest.v1.md: "e.outEdges/e.inEdges become
// View.OutEdges/InEdges; the stage stays additive and kill-gated off by
// default. Imports graph_expansion_policy.go, graph_path_walk.go and
// graph_context.go from the crosslink owner and graph_path_receipts.go,
// graph_node_ref.go and the authority helpers from the authority-maintenance
// owner; redeclares none of them."
//
// Adaptation at the type seam: e.mu.RLock()/e.AllMemories() become the
// caller-supplied pool (the stage-2 candidate pool, already archive- and
// exclusion-filtered — the same pool recall_bm25f.go/recall_dense.go read);
// bounded fanout/visited/token-budget are the contract's own fixed numbers
// (8, 64, 4096 — "Stage 8" paragraph) rather than the quarry's
// RecallOptions-overridable graphStageConfigFor, since the contract states
// them as this stage's own compute bound, not a caller knob. RecallOptions
// is seam.RecallOptions (ruling 34), read only for GraphTopN. The quarry's
// SearchResult/GraphExpansionDetails (Engine-native output rows) become
// RecallGraphExpandedItem, a type this file owns since no ported file
// declares that shape; the caller (recall.go, the join) is expected to fold
// it into the wire PalaceRecallItem.
//
// BLOCKED ON OTHER LEAVES (report this, do not stub any of it):
// AuthorityExclusionProjection + NewAuthorityExclusionProjectionFromClassed
// (authority-maintenance, authority_exclusion.go); GraphExpansionPolicy +
// NewGraphExpansionPolicy (crosslink, graph_expansion_policy.go);
// GraphExpansionPath + WalkGraphExpansion (crosslink, graph_path_walk.go);
// GraphPathReceipt + NewGraphPathReceiptFromWalkDecision (authority-
// maintenance, graph_path_receipts.go, ruling 45 — recall_graph_rerank.go
// and recall_graph_token_pack.go already need this same type). None of
// these six names exist in this worktree yet (verified by `go build` at
// port time); this file therefore cannot build or be witnessed until they
// land. It uses their quarry names exactly as
// contracts/catalog/palace-port-manifest.v1.md commits those leaves to, so
// integration is a build-and-fix, not a rewrite.

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	graphExpansionFanout       = 8
	graphExpansionVisitedNodes = 64
	graphExpansionTokenBudget  = 4096
	graphExpansionDefaultTopN  = 5
)

// RecallGraphExpandedItem is one graph-stage-appended result, additive to the
// flat prefix. It carries the same evidence trace a flat result would, plus
// the walk provenance the contract requires on every admitted neighbour.
type RecallGraphExpandedItem struct {
	ID              int64
	Score           float64
	Trace           *FusionTrace
	Origin          XRankOrigin
	QueryScore      float64
	Distance        int
	DistancePenalty float64
	Receipts        []GraphPathReceipt
}

// graphStageQueryCandidates rescoresthe pool against query/vector so that a
// walked neighbour outside the flat prefix still has raw per-arm evidence for
// the soft-relevance gate (stage 8's independent-evidence requirement) —
// exactly the arms recall_bm25f.go/recall_dense.go/recall_fusion.go already
// run for the flat pipeline, reused here rather than reimplemented.
func graphStageQueryCandidates(ctx context.Context, view View, pool map[int64]Memory, cohort VectorCohort, query string, vector []float32) (map[int64]FusedCandidate, error) {
	if len(pool) == 0 {
		return nil, nil
	}
	ordered := make([]Memory, 0, len(pool))
	for _, m := range pool {
		ordered = append(ordered, m)
	}
	stats := NewFieldStats()
	stats.Rebuild(ordered)
	anchors := NewAnchorIndex()
	anchors.Rebuild(ordered)

	lexical := BM25FCandidates(stats, pool, query, 0)
	anchorHits := anchors.LookupText(query)
	anchorRanked := RankAnchorIDs(anchorHits, "")
	dense, err := DenseCandidates(ctx, view, cohort, pool, vector, len(pool))
	if err != nil {
		return nil, err
	}
	fused := FuseRRF(FusionArms{Lexical: lexical, Anchor: anchorRanked, Dense: dense})
	candidates := make(map[int64]FusedCandidate, len(fused))
	for _, candidate := range fused {
		candidates[candidate.ID] = candidate
	}
	return candidates, nil
}

// ApplyGraphStage is stage 8. results is the flat, post-authority prefix in
// its final order; pool is the same stage-2 candidate pool every other arm
// read; database names the View for NodeRef construction
// (graph_typed_edge_lift.go's "memory" kind). It returns the additive items
// only — the caller appends them after results, never reorders results
// itself, matching the contract's "may never rewrite or reorder the
// flat-plus-authority prefix."
func ApplyGraphStage(ctx context.Context, view View, database string, pool map[int64]Memory, results []FusedCandidate, intent AuthorityIntent, authorityClaims, graphClaims []ClassedSemanticEdge, opts seam.RecallOptions, cohort VectorCohort, vector []float32, log *slog.Logger) ([]RecallGraphExpandedItem, *GraphPackedBundle) {
	if !opts.GraphExpand || len(results) == 0 || len(graphClaims) == 0 {
		return nil, nil
	}

	seedCount := opts.GraphTopN
	if seedCount <= 0 {
		seedCount = graphExpansionDefaultTopN
	}
	if seedCount > len(results) {
		seedCount = len(results)
	}
	seedRefs := make([]NodeRef, 0, seedCount)
	seedCandidates := make([]XRankCandidate, 0, seedCount)
	memoryByRef := make(map[NodeRef]int64, seedCount)
	flatIDs := make(map[int64]struct{}, len(results))
	for _, result := range results {
		flatIDs[result.ID] = struct{}{}
	}
	for _, result := range results[:seedCount] {
		ref, err := NewNodeRef(database, legacyNodeKind, recallStableID(result.ID))
		if err != nil {
			continue
		}
		seedRefs = append(seedRefs, ref)
		seedCandidates = append(seedCandidates, XRankCandidate{Ref: ref, QueryScore: result.FusionScore})
		memoryByRef[ref] = result.ID
	}
	if len(seedRefs) == 0 {
		return nil, nil
	}

	walk, err := WalkGraphExpansion(seedRefs, graphClaims, NewGraphExpansionPolicy(intent), graphExpansionFanout, graphExpansionVisitedNodes)
	if err != nil {
		if log != nil {
			log.Warn("palace recall graph expansion skipped", "module", string(seam.ModulePalaceRecall), "database", database, "cause", err.Error())
		}
		return nil, nil
	}
	queryCandidates, err := graphStageQueryCandidates(ctx, view, pool, cohort, opts.Query, vector)
	if err != nil {
		if log != nil {
			log.Warn("palace recall graph expansion evidence build failed", "module", string(seam.ModulePalaceRecall), "database", database, "cause", err.Error())
		}
		return nil, nil
	}

	var excluded *AuthorityExclusionProjection
	if intent == AuthorityIntentCurrent {
		excluded = NewAuthorityExclusionProjectionFromClassed(authorityClaims)
	}
	paths := make([]GraphExpansionPath, 0, len(walk.Nodes))
	neighbors := make([]SoftRelNeighbor, 0, len(walk.Nodes))
	for _, path := range walk.Nodes {
		id, ok := memoryByRef[path.Node]
		if !ok {
			id, ok = recallMemoryIDForNode(path.Node)
		}
		if !ok || excluded.IsExcluded(path.Node) || len(path.Path) == 0 {
			continue
		}
		if _, alreadyFlat := flatIDs[id]; alreadyFlat {
			continue
		}
		candidate := queryCandidates[id]
		if candidate.ID == 0 {
			candidate = FusedCandidate{ID: id}
		}
		last := path.Path[len(path.Path)-1]
		paths = append(paths, path)
		neighbors = append(neighbors, SoftRelNeighbor{
			Candidate: candidate, RelationType: last.RelationType,
			RelationClass: ClassifySoftRelRelation(last.RelationType),
		})
	}
	if len(neighbors) == 0 {
		return nil, nil
	}

	gated := GateSoftRelNeighbors(neighbors)
	expanded := make([]XRankCandidate, 0, len(gated.Candidates))
	for index, decision := range gated.Decisions {
		if decision.Outcome == SoftRelOutcomeRejected ||
			(decision.Outcome == SoftRelOutcomeDelegated && !softrelHardClass(decision.RelationClass)) {
			continue
		}
		receipt, err := NewGraphPathReceiptFromWalkDecision(paths[index], decision)
		if err != nil {
			if log != nil {
				log.Warn("palace recall graph neighbor rejected without complete receipt", "module", string(seam.ModulePalaceRecall), "database", database, "id", decision.ID, "cause", err.Error())
			}
			continue
		}
		candidate := neighbors[index].Candidate
		expanded = append(expanded, XRankCandidate{
			Ref: paths[index].Node, QueryScore: candidate.FusionScore,
			Distance: len(paths[index].Path), Receipts: []GraphPathReceipt{receipt},
		})
	}
	if len(expanded) == 0 {
		return nil, nil
	}

	ranked := XRankRerankExpandedBundle(XRankBundle{Seeds: seedCandidates, Expanded: expanded})
	ranked = graphStagePreserveSeedOrder(ranked, seedRefs)
	bodies := make(map[NodeRef]string, len(memoryByRef))
	for ref, id := range memoryByRef {
		if m, ok := pool[id]; ok {
			bodies[ref] = m.Subject
		}
	}
	packed := PackXRankResults(ranked, bodies, graphExpansionTokenBudget)

	staged := make([]RecallGraphExpandedItem, 0, len(packed.Items))
	for _, item := range packed.Items {
		var matched *XRankResult
		for i := range ranked {
			if ranked[i].Ref.String() == item.Identity {
				matched = &ranked[i]
				break
			}
		}
		if matched == nil || matched.Origin != XRankOriginExpanded || len(matched.Receipts) == 0 {
			continue
		}
		id, ok := memoryByRef[matched.Ref]
		if !ok {
			continue
		}
		var trace *FusionTrace
		if candidate, ok := queryCandidates[id]; ok {
			trace = candidate.Trace
		}
		staged = append(staged, RecallGraphExpandedItem{
			ID: id, Score: matched.Score, Trace: trace, Origin: matched.Origin,
			QueryScore: matched.QueryScore, Distance: matched.Distance,
			DistancePenalty: matched.DistancePenalty, Receipts: matched.Receipts,
		})
	}
	return staged, &packed
}

// recallStableID and recallMemoryIDForNode are this file's own thin
// convenience wrapper around graph_typed_edge_lift.go's memory NodeRef
// convention (legacyNodeKind = "memory", stable ID = the decimal memory ID).
// They are not a second identity bridge: LiftStoredEdge is still the sole
// producer of a NodeRef from a stored edge endpoint (ruling 41); these two
// functions only reconstruct/read that same convention for a seed or a
// walked node this stage already holds by memory ID.
func recallStableID(id int64) string {
	return strconv.FormatInt(id, 10)
}

func recallMemoryIDForNode(ref NodeRef) (int64, bool) {
	if ref.Kind != legacyNodeKind {
		return 0, false
	}
	id, err := strconv.ParseInt(ref.StableID, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

func graphStagePreserveSeedOrder(ranked []XRankResult, seeds []NodeRef) []XRankResult {
	byRef := make(map[NodeRef]XRankResult, len(ranked))
	for _, item := range ranked {
		byRef[item.Ref] = item
	}
	ordered := make([]XRankResult, 0, len(ranked))
	seen := make(map[NodeRef]struct{}, len(ranked))
	for _, seed := range seeds {
		if item, ok := byRef[seed]; ok {
			ordered = append(ordered, item)
			seen[seed] = struct{}{}
		}
	}
	for _, item := range ranked {
		if _, ok := seen[item.Ref]; ok {
			continue
		}
		ordered = append(ordered, item)
	}
	return ordered
}
