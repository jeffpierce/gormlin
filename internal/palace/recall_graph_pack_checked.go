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

// packXRankResultsChecked joins each ranked result to its body and fails when a
// body is missing or an item cannot serialize; the caller retains the flat
// prefix. The receipts were built by this recall and are carried as they are.
func packXRankResultsChecked(results []XRankResult, bodies map[NodeRef]string, budget int) (GraphPackedBundle, error) {
	items := make([]GraphRankedItem, 0, len(results))
	for _, result := range results {
		body, ok := bodies[result.Ref]
		if !ok {
			return GraphPackedBundle{}, fmt.Errorf("graph result %s is missing its eligible body", result.Ref.String())
		}
		items = append(items, GraphRankedItem{Identity: result.Ref.String(), Rank: result.Rank,
			Body: body, Receipts: cloneGraphPathReceipts(result.Receipts)})
	}
	return packGraphRankedBundleChecked(GraphRankedBundle{Items: items}, budget)
}
