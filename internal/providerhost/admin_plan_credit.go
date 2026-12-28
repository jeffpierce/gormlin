package providerhost

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadProviderPlanCreditAccounts is RAM-pilot scaffolding (contracts/host-3410-cal.md,
// scratch only, never merge): the hosted runner configures no provider accounts,
// so the plan-credit projection gets one synthetic Ollama Max account. A
// configuration that carries any account is refused with a typed error rather
// than mapped or replaced. No receipt is logged here: this runs per usage read.
func (r *AdminReader) ReadProviderPlanCreditAccounts(ctx context.Context) ([]seam.ProviderTopologyAccount, error) {
	if ctx == nil || ctx.Err() != nil || r == nil || r.config == nil {
		return nil, adminError(seam.CodeRouteUnavailable, "topology_dependencies_unavailable")
	}
	snapshot, err := r.config.Read(ctx)
	if err != nil {
		return nil, adminReadFailure(err, "configuration_unavailable")
	}
	if snapshot.Config.Providers != nil && len(snapshot.Config.Providers.Desired.Accounts) != 0 {
		return nil, adminError(seam.CodeRouteUnavailable, "pilot_plan_credit_fixture_requires_no_accounts")
	}
	// AddDate normalizes across month ends, so the resulting day always exists.
	day := time.Now().UTC().AddDate(0, 0, -10).Day()
	return []seam.ProviderTopologyAccount{{ID: fmt.Sprintf("%032x", 4000004), VendorID: "ollama",
		PlanCreditPlan: seam.PlanCreditMax, PlanCreditBillingDay: &day}}, nil
}

var _ seam.ProviderPlanCreditReader = (*AdminReader)(nil)
