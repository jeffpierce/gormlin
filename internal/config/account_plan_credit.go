package config

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func applyAccountPlanCreditValue(c Config, edit seam.AccountPlanCreditEdit) (Config, error) {
	if c.Providers == nil {
		return Config{}, invalidPolicy("This profile has no provider accounts to configure.")
	}
	accountID := strings.TrimSpace(edit.AccountID)
	if accountID == "" {
		return Config{}, invalidPolicy("A plan credit edit must name one account.")
	}
	state := c.Providers.DeepCopy()
	for i := range state.Desired.Accounts {
		account := &state.Desired.Accounts[i]
		if account.ID != accountID {
			continue
		}
		if account.VendorID != "VENDOR-OLLAMA" {
			return Config{}, invalidPolicy("Plan credit applies only to Ollama accounts.")
		}
		account.PlanCreditPlan = strings.TrimSpace(string(edit.Plan))
		account.PlanCreditCustomAmount = strings.TrimSpace(edit.CustomAmount)
		account.PlanCreditBillingDay = nil
		if edit.BillingDay != nil {
			day := *edit.BillingDay
			account.PlanCreditBillingDay = &day
		}
		if account.PlanCreditPlan == "" {
			account.PlanCreditCustomAmount = ""
			account.PlanCreditBillingDay = nil
		}
		c.Providers = &state
		return c, nil
	}
	return Config{}, invalidPolicy("That account is not in the current provider configuration.")
}

func (a *Authority) logPlanCreditSet(cmd seam.ConfigApplyCommand, receipt seam.ConfigApplyReceipt) {
	edit := cmd.Patch.AccountPlanCredit
	if edit == nil || receipt.Outcome != "applied" || receipt.ResultingRevision == nil {
		return
	}
	var day any = "unset"
	if edit.BillingDay != nil {
		day = *edit.BillingDay
	}
	a.log.Info("provider.account.plan_credit.set", "receipt", true, "module", "config", "operation_id", cmd.CommandID,
		"account_id", edit.AccountID, "plan", edit.Plan, "billing_day", day,
		"config_revision", *receipt.ResultingRevision, "cause", "operator_configuration_edit")
}
