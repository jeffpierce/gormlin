package palace

import "fmt"

func failedGraphExpansion(cause string, walked ...GraphExpansionWalk) *GraphPackedBundle {
	result := &GraphPackedBundle{Items: []GraphRankedItem{}, BudgetTokens: graphExpansionTokenBudget,
		Status: "failed", FailureCause: cause}
	if len(walked) != 0 {
		result.WalkLimited = len(walked[0].CapHits) > 0
		result.WalkCapHits = append([]GraphExpansionCapHit(nil), walked[0].CapHits...)
	}
	return result
}

func completedEmptyGraphExpansion(walk GraphExpansionWalk) *GraphPackedBundle {
	packed := PackGraphRankedBundle(GraphRankedBundle{}, graphExpansionTokenBudget)
	packed.WalkLimited, packed.WalkCapHits = len(walk.CapHits) > 0, append([]GraphExpansionCapHit(nil), walk.CapHits...)
	return &packed
}

// packXRankResultsChecked makes the production handoff fail closed when a
// body or a complete, subject-matching receipt is missing or cannot serialize.
// No partial bundle escapes on error; the caller retains the flat prefix.
func packXRankResultsChecked(results []XRankResult, bodies map[NodeRef]string, budget int) (GraphPackedBundle, error) {
	items := make([]GraphRankedItem, 0, len(results))
	for _, result := range results {
		body, ok := bodies[result.Ref]
		if !ok {
			return GraphPackedBundle{}, fmt.Errorf("graph result %s is missing its eligible body", result.Ref.String())
		}
		if result.Origin == XRankOriginExpanded && len(result.Receipts) == 0 {
			return GraphPackedBundle{}, fmt.Errorf("graph result %s is missing its path receipt", result.Ref.String())
		}
		for _, receipt := range result.Receipts {
			if err := receipt.Validate(); err != nil {
				return GraphPackedBundle{}, fmt.Errorf("graph result %s has invalid path receipt: %w", result.Ref.String(), err)
			}
			subject, ok := receipt.SubjectNode()
			if !ok || subject != result.Ref {
				return GraphPackedBundle{}, fmt.Errorf("graph result %s has a mismatched path receipt", result.Ref.String())
			}
		}
		items = append(items, GraphRankedItem{Identity: result.Ref.String(), Rank: result.Rank,
			Body: body, Receipts: cloneGraphPathReceipts(result.Receipts)})
	}
	return packGraphRankedBundleChecked(GraphRankedBundle{Items: items}, budget)
}
