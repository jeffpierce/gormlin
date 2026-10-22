package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ActiveUsage observes this host's admitted operations without touching a
// provider. Historical ledger rows cannot establish current session liveness.
func (a *Authority) ActiveUsage(ctx context.Context, filter seam.UsageFilter, selectedID seam.OpaqueID) (seam.UsageLiveProjection, error) {
	r := seam.UsageLiveProjection{AsOf: time.Now().UTC(), Scope: "current_host"}
	if err := ctx.Err(); err != nil {
		return r, err
	}
	if selectedID != "" {
		binding, metadata, err := a.selectedUsageBinding(ctx, selectedID)
		if err != nil {
			return r, err
		}
		r.SelectedBinding = &binding
		r.SelectedMetadata = &metadata
	}
	sessions := make(map[seam.OpaqueID]struct{})
	operations := 0
	a.mu.Lock()
	for _, op := range a.inFlight {
		if op.terminal || !a.matchesUsageFilter(op, filter) {
			continue
		}
		operations++
		sessions[op.conversationID] = struct{}{}
	}
	a.mu.Unlock()
	count := len(sessions)
	r.ActiveSessions = &count
	r.ActiveOperations = &operations
	r.AsOf = time.Now().UTC()
	return r, nil
}

func (a *Authority) matchesUsageFilter(op *opState, filter seam.UsageFilter) bool {
	b := op.binding
	return (filter.ConversationID == "" || filter.ConversationID == op.conversationID) &&
		(filter.AccountID == "" || filter.AccountID == b.AccountID) &&
		(filter.RouteInstanceID == "" || filter.RouteInstanceID == b.RouteInstanceID) &&
		(filter.ModelBindingID == "" || filter.ModelBindingID == b.ModelBindingID) &&
		(filter.BillingLaneID == "" || filter.BillingLaneID == op.usageMetadata.BillingLaneID)
}
