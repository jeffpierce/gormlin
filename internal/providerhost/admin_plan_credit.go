package providerhost

import (
	"context"
	"fmt"
	"time"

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
	out := []seam.ProviderTopologyAccount{}
	if snapshot.Config.Providers != nil {
		accounts := snapshot.Config.Providers.Desired.Accounts
		out = make([]seam.ProviderTopologyAccount, 0, len(accounts))
		for _, account := range accounts {
			row := seam.ProviderTopologyAccount{ID: account.ID, VendorID: account.VendorID,
				PlanCreditPlan: seam.PlanCreditPlan(account.PlanCreditPlan), PlanCreditCustomAmount: account.PlanCreditCustomAmount}
			if account.PlanCreditBillingDay != nil {
				day := *account.PlanCreditBillingDay
				row.PlanCreditBillingDay = &day
			}
			out = append(out, row)
		}
	}
	if len(out) == 0 {
		out = append(out, r.pilotPlanCreditAccount())
	}
	return out, nil
}

// pilotPlanCreditAccount is RAM-pilot scaffolding (contracts/host-3410-cal.md):
// the hosted runner configures no providers, so the plan-credit projection path
// needs one synthetic Ollama subscription account. It is reached only when the
// read configuration yields no accounts; a configured account is never replaced.
func (r *AdminReader) pilotPlanCreditAccount() seam.ProviderTopologyAccount {
	// AddDate normalizes across month ends, so the resulting day always exists.
	day := time.Now().UTC().AddDate(0, 0, -10).Day()
	row := seam.ProviderTopologyAccount{ID: fmt.Sprintf("%032x", 4000004), VendorID: "ollama",
		PlanCreditPlan: seam.PlanCreditMax, PlanCreditBillingDay: &day}
	if r.log != nil {
		r.log.Debug("provider.plan_credit.fixture_account", "module", "providerhost", "receipt", true,
			"account_id", row.ID, "vendor_id", row.VendorID, "plan", row.PlanCreditPlan,
			"billing_day", day, "cause", "configured_accounts_empty")
	}
	return row
}

var _ seam.ProviderPlanCreditReader = (*AdminReader)(nil)
