package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *AdminReader) ReadProviderPlanCreditAccounts(ctx context.Context) ([]seam.ProviderTopologyAccount, error) {
	if ctx == nil || ctx.Err() != nil || r == nil || r.config == nil {
		return nil, adminError(seam.CodeRouteUnavailable, "topology_dependencies_unavailable")
	}
	snapshot, err := r.config.Read(ctx)
	if err != nil {
		return nil, adminReadFailure(err, "configuration_unavailable")
	}
	if snapshot.Config.Providers == nil {
		return []seam.ProviderTopologyAccount{}, nil
	}
	accounts := snapshot.Config.Providers.Desired.Accounts
	out := make([]seam.ProviderTopologyAccount, 0, len(accounts))
	for _, account := range accounts {
		row := seam.ProviderTopologyAccount{ID: account.ID, VendorID: account.VendorID,
			PlanCreditPlan: seam.PlanCreditPlan(account.PlanCreditPlan), PlanCreditCustomAmount: account.PlanCreditCustomAmount}
		if account.PlanCreditBillingDay != nil {
			day := *account.PlanCreditBillingDay
			row.PlanCreditBillingDay = &day
		}
		out = append(out, row)
	}
	return out, nil
}

var _ seam.ProviderPlanCreditReader = (*AdminReader)(nil)
