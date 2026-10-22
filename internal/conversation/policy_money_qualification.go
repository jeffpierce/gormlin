package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

func qualifiedMoneyParkDecision(view seam.UsageAttemptView, attemptID seam.OpaqueID) bool {
	d := view.MoneyPolicyDecision
	if d == nil || d.Rule == nil || d.Summary == nil {
		return false
	}
	rule, summary := d.Rule, d.Summary
	if d.AttemptID != attemptID || d.PolicyID == "" || d.PolicyID != rule.PolicyID || d.Outcome != "held" || d.DecisionID == "" ||
		!qualifiedPolicyRevision(view, d.ConfigRevision, d.PolicyID, "money") || !d.CreatedAt.Equal(view.Attribution.AdmittedAt) ||
		!rule.Enabled || rule.InactiveReason != "" || !seam.ValidMoneyAmount(rule.LimitAmount) || !seam.ValidMoneyCurrency(rule.Currency) ||
		!rule.WindowEnd.After(rule.WindowStart) || !seam.UsageMatchesPolicyScope(view.Attribution, rule.Scope) ||
		summary.Scope != rule.Scope || summary.Currency != rule.Currency ||
		!summary.WindowStart.Equal(rule.WindowStart) || !summary.WindowEnd.Equal(rule.WindowEnd) ||
		!seam.ValidMoneyAmount(summary.ValuedSubtotal) {
		return false
	}
	comparison, valid := seam.CompareMoneyAmounts(summary.ValuedSubtotal, rule.LimitAmount)
	return valid && comparison >= 0
}
