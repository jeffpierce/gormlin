package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// prepareProviderContext operates only on detached request views. Accepted
// commands, transcript rows, working journals and queued inputs retain identity.
// The prepared request carries the window it was budgeted against.
func (a *Authority) prepareProviderContext(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest) (seam.DispatchRequest, error) {
	job.hostToolPolicy, _ = adapter.(seam.HostToolWindowPolicy)
	var budgeted *seam.DispatchContextBudget
	prepared, err := a.prepareBudgetedContext(ctx, job, adapter, req, &budgeted)
	prepared.ContextBudget = budgeted
	return prepared, err
}

func (a *Authority) prepareBudgetedContext(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, budgeted **seam.DispatchContextBudget) (seam.DispatchRequest, error) {
	req.ContextPreparationNoEffect = nil
	if req.Purpose == "" && req.Binding.ExecutionMode == seam.ExecutionModeNativeAgent {
		if nativeThreadNeedsSummary(req) {
			return a.prepareNativeSummarySeed(ctx, job, adapter, req, budgeted)
		}
		return a.prepareNativeContext(ctx, job, adapter, req, budgeted)
	}
	return a.prepareHostContext(ctx, job, adapter, req, budgeted)
}
