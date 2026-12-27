package palace

// Provenance: ported from the earlier implementation (2026-09-21).
// Recall stage 8: graph expansion, kill-gated off by default. It walks from
// the top seeds under bounded fanout 8, 64 visited nodes and a 4096-token
// pack budget, drops excluded nodes and IDs already in the flat prefix,
// applies the soft-relevance gate, and admits a neighbour only with a path
// receipt that validates both at admission and at packing. Reranking
// preserves the seed prefix order. The stage is additive; any walk, receipt
// or packing failure logs a cause and returns that prefix unchanged.
// e.outEdges/e.inEdges become View.OutEdges/InEdges. It imports
// graph_expansion_policy.go, graph_path_walk.go and graph_context.go from the
// crosslink owner and graph_path_receipts.go, graph_node_ref.go and the
// authority helpers from the authority-maintenance owner; it redeclares none
// of them.
//
// Adaptation at the type seam: e.mu.RLock()/e.AllMemories() become the
// caller-supplied pool (the stage-2 candidate pool, already archive- and
// exclusion-filtered — the same pool recall_bm25f.go/recall_dense.go read);
// bounded fanout/visited/token-budget are the contract's own fixed numbers
// (8, 64, 4096) rather than the earlier
// RecallOptions-overridable graphStageConfigFor, since the contract states
// them as this stage's own compute bound, not a caller knob. RecallOptions
// is seam.RecallOptions, read only for GraphTopN. The earlier
// SearchResult/GraphExpansionDetails (Engine-native output rows) become
// RecallGraphExpandedItem, a type this file owns since no ported file
// declares that shape; the caller (recall.go, the join) is expected to fold
// it into the wire PalaceRecallItem.
//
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

// ApplyGraphStage is stage 8. results is the flat, post-authority prefix in
// its final order; pool is the same stage-2 candidate pool every other arm
// read; database names the View for NodeRef construction
// (graph_typed_edge_lift.go's "memory" kind). It returns the additive items
// only — the caller appends them after results, never reorders results
// itself, matching the contract's "may never rewrite or reorder the
// flat-plus-authority prefix."
func ApplyGraphStage(ctx context.Context, view View, database string, pool map[int64]Memory, results []FusedCandidate, intent AuthorityIntent, authorityClaims []ClassedSemanticEdge, adjacency map[NodeRef][]walkCandidate, opts seam.RecallOptions, cohort VectorCohort, vector []float32, stats *FieldStats, anchors *AnchorIndex, log *slog.Logger) ([]RecallGraphExpandedItem, *GraphPackedBundle) {
	if !opts.GraphExpand {
		return nil, nil
	}
	if len(results) == 0 {
		packed := PackGraphRankedBundle(GraphRankedBundle{}, graphExpansionTokenBudget)
		return nil, &packed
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
		if _, eligible := pool[result.ID]; !eligible {
			continue
		}
		ref, err := NewNodeRef(database, legacyNodeKind, recallStableID(result.ID))
		if err != nil {
			continue
		}
		seedRefs = append(seedRefs, ref)
		seedCandidates = append(seedCandidates, XRankCandidate{Ref: ref, QueryScore: result.FusionScore})
		memoryByRef[ref] = result.ID
	}
	if len(seedRefs) != seedCount {
		if log != nil {
			log.Warn("palace recall graph expansion skipped", "module", string(seam.ModulePalaceRecall), "database", database, "cause", "no_eligible_seeds")
		}
		return nil, failedGraphExpansion("no_eligible_seeds")
	}

	walk, err := walkSemanticPathsOver(seedRefs, adjacency, NewGraphExpansionPolicy(intent), graphExpansionFanout, graphExpansionVisitedNodes)
	if err != nil {
		if log != nil {
			log.Warn("palace recall graph expansion skipped", "module", string(seam.ModulePalaceRecall), "database", database, "cause", err.Error())
		}
		return nil, failedGraphExpansion("walk_failed")
	}
	if len(walk.Nodes) == 0 {
		return nil, completedEmptyGraphExpansion(walk)
	}
	queryCandidates, err := graphStageQueryCandidates(ctx, view, pool, stats, anchors, cohort, opts.Query, vector)
	if err != nil {
		if log != nil {
			log.Warn("palace recall graph expansion evidence build failed", "module", string(seam.ModulePalaceRecall), "database", database, "cause", err.Error())
		}
		return nil, failedGraphExpansion("query_evidence_failed", walk)
	}

	var excluded *AuthorityExclusionProjection
	if intent == AuthorityIntentCurrent {
		excluded = NewAuthorityExclusionProjectionFromClassed(authorityClaims)
	}
	paths := make([]GraphExpansionPath, 0, len(walk.Nodes))
	neighbors := make([]SoftRelNeighbor, 0, len(walk.Nodes))
	skippedIdentity, skippedPool := 0, 0
	for _, path := range walk.Nodes {
		id, ok := recallMemoryIDForNode(path.Node)
		if !ok || path.Node.Namespace != database || recallStableID(id) != path.Node.StableID {
			skippedIdentity++
			continue
		}
		if _, eligible := pool[id]; !eligible {
			skippedPool++
			continue
		}
		if excluded.IsExcluded(path.Node) || len(path.Path) == 0 {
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
	if log != nil {
		log.Debug("palace recall graph eligibility", "module", string(seam.ModulePalaceRecall), "database", database,
			"walk_nodes", len(walk.Nodes), "eligible_neighbors", len(neighbors), "skipped_identity", skippedIdentity, "skipped_pool", skippedPool)
	}
	if len(neighbors) == 0 {
		return nil, completedEmptyGraphExpansion(walk)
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
			return nil, failedGraphExpansion("receipt_invalid", walk)
		}
		candidate := neighbors[index].Candidate
		// Retain only a receipt-qualified neighbor belonging to this View's
		// eligible pool. Its body and identity must survive the packing join.
		memoryByRef[paths[index].Node] = candidate.ID
		expanded = append(expanded, XRankCandidate{
			Ref: paths[index].Node, QueryScore: candidate.FusionScore,
			Distance: len(paths[index].Path), Receipts: []GraphPathReceipt{receipt},
		})
	}
	if len(expanded) == 0 {
		return nil, completedEmptyGraphExpansion(walk)
	}

	ranked := XRankRerankExpandedBundle(XRankBundle{Seeds: seedCandidates, Expanded: expanded})
	ranked = graphStagePreserveSeedOrder(ranked, seedRefs)
	bodies := make(map[NodeRef]string, len(memoryByRef))
	for ref, id := range memoryByRef {
		if m, ok := pool[id]; ok {
			bodies[ref] = m.Subject
		}
	}
	packed, err := packXRankResultsChecked(ranked, bodies, graphExpansionTokenBudget)
	if err != nil {
		if log != nil {
			log.Warn("palace recall graph expansion packing failed", "module", string(seam.ModulePalaceRecall), "database", database, "cause", err.Error())
		}
		return nil, failedGraphExpansion("packing_failed", walk)
	}
	packed.WalkLimited, packed.WalkCapHits = len(walk.CapHits) > 0, append([]GraphExpansionCapHit(nil), walk.CapHits...)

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
// producer of a NodeRef from a stored edge endpoint; these two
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
