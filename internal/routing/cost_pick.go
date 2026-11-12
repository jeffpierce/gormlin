package routing

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CostSource prices one request on Auto's candidate members
// (internal/routecost.Estimator). pending is the estimated size of the message
// being sent; conversationID is "" for a request with no conversation history
// of its own (a DAG task), which is then sized from pending alone.
type CostSource interface {
	Costs(ctx context.Context, conversationID seam.OpaqueID, pool Pool, candidates []int, pending PendingInput) CostReport
}

// Priced is what the cost step needs beyond the level: where prices come from
// and the request it prices. A nil Costs makes PickPriced a plain Pick.
type Priced struct {
	Costs          CostSource
	ConversationID seam.OpaqueID
	Pending        PendingInput
	// Windows resolves a candidate's window for this conversation. Candidates
	// that would force compaction are dropped from the comparison (cost_window.go).
	// Nil skips the check.
	Windows WindowSource
}

// PickPriced is the one place a level becomes a member: Pick finds the member
// at the decided level, and for the Auto pool the cheapest priced candidate at
// or above that level replaces it (ChooseByCost). Chat sends, DAG task
// admission and review retries all come through here. Any other pool, or no
// cost source, is exactly Pick.
func PickPriced(ctx context.Context, pool Pool, level int, effort string, images int, noImage func(i int) bool, p Priced) (Decision, error) {
	decision, err := Pick(pool, level, effort, images, noImage)
	if err != nil || p.Costs == nil || pool.ID != AutoPoolID {
		return decision, err
	}
	candidates := CostCandidates(pool, level, images, noImage)
	report := p.Costs.Costs(ctx, p.ConversationID, pool, candidates, p.Pending)
	applyWindows(ctx, &report, p.Windows)
	return ChooseByCost(pool, decision, report), nil
}
