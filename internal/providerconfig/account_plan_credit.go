package providerconfig

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validatePlanCredit(report *ValidationReport, desired Desired) {
	for i, account := range desired.Accounts {
		path := fmt.Sprintf("accounts[%d]", i)
		plan := strings.TrimSpace(account.PlanCreditPlan)
		if plan == "" {
			if account.PlanCreditCustomAmount != "" || account.PlanCreditBillingDay != nil {
				report.errorf(ErrorSchema, path+".plan_credit_plan", "billing day and custom credit require a selected plan")
			}
			continue
		}
		if account.VendorID != "VENDOR-OLLAMA" {
			report.errorf(ErrorSchema, path+".plan_credit_plan", "plan credit applies only to Ollama accounts")
			continue
		}
		cloudRoute := false
		for _, route := range desired.Routes {
			if route.AccountID == account.ID && (route.TypeID == RouteTypeOllamaSubscriptionCloudHTTP || route.TypeID == RouteTypeOllamaSubscriptionLocalRelay) {
				cloudRoute = true
				break
			}
		}
		if !cloudRoute {
			report.errorf(ErrorSchema, path+".plan_credit_plan", "plan credit applies to Ollama cloud accounts")
		}
		switch seam.PlanCreditPlan(plan) {
		case seam.PlanCreditFree, seam.PlanCreditPro, seam.PlanCreditMax, seam.PlanCreditTeam:
			if account.PlanCreditCustomAmount != "" {
				report.errorf(ErrorSchema, path+".plan_credit_custom_amount", "published plans do not accept a custom credit amount")
			}
		case seam.PlanCreditCustom:
			if !seam.ValidMoneyAmount(account.PlanCreditCustomAmount) {
				report.errorf(ErrorSchema, path+".plan_credit_custom_amount", "custom monthly credit must be a nonnegative decimal amount")
			}
		default:
			report.errorf(ErrorSchema, path+".plan_credit_plan", "plan must be free, pro, max, team, or custom")
		}
		if account.PlanCreditBillingDay != nil && (*account.PlanCreditBillingDay < 1 || *account.PlanCreditBillingDay > 31) {
			report.errorf(ErrorSchema, path+".plan_credit_billing_day", "billing day must be from 1 through 31")
		}
	}
}
