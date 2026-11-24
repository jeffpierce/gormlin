package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validatePolicyRulingCommand(command seam.PolicyParkRulingCommand) error {
	switch command.Action {
	case seam.PolicyParkSendOnce, seam.PolicyParkCancel:
		if command.Raise != nil {
			return journalError(seam.CodeProtocolUnqualified, "policy_ruling_unexpected_raise", "The policy park ruling is invalid.")
		}
	case seam.PolicyParkRaise:
		if command.Raise == nil || !command.Raise.OnlyCeilingRules() {
			return journalError(seam.CodeProtocolUnqualified, "policy_ruling_raise_shape", "Raise must contain one or more typed ceiling rules.")
		}
	default:
		return journalError(seam.CodeProtocolUnqualified, "policy_ruling_action_invalid", "The policy park ruling action is invalid.")
	}
	return nil
}

func validatePolicyRulingRaise(patch *seam.ConfigPatch, view seam.UsageAttemptView) error {
	if patch == nil || !patch.OnlyCeilingRules() {
		return journalError(seam.CodeProtocolUnqualified, "policy_ruling_raise_shape", "Raise must contain one or more typed ceiling rules.")
	}
	if patch.RequestLimit != nil {
		policyID, scope := patch.RequestLimit.PolicyID, patch.RequestLimit.Scope
		if policyID == "" || scope == (seam.RequestLimitScope{}) || view.PolicyDecision == nil || view.PolicyDecision.Outcome != "held" || view.PolicyDecision.Rule == nil ||
			view.PolicyDecision.PolicyID != policyID || view.PolicyDecision.Rule.PolicyID != policyID || view.PolicyDecision.Rule.Scope != scope {
			return journalError(seam.CodeProtocolUnqualified, "policy_ruling_count_scope_mismatch", "Raise must edit the exact held request rule.")
		}
	}
	if patch.TimeLimit != nil {
		policyID, scope := patch.TimeLimit.PolicyID, patch.TimeLimit.Scope
		if policyID == "" || scope == (seam.RequestLimitScope{}) || view.TimePolicyDecision == nil || view.TimePolicyDecision.Outcome != "held" || view.TimePolicyDecision.Rule == nil ||
			view.TimePolicyDecision.PolicyID != policyID || view.TimePolicyDecision.Rule.PolicyID != policyID || view.TimePolicyDecision.Rule.Scope != scope {
			return journalError(seam.CodeProtocolUnqualified, "policy_ruling_time_scope_mismatch", "Raise must edit the exact held elapsed-time rule.")
		}
	}
	if patch.MoneyLimit != nil {
		rule := patch.MoneyLimit
		policyID, scope := rule.PolicyID, rule.Scope
		decision := view.MoneyPolicyDecision
		if policyID == "" || scope == (seam.RequestLimitScope{}) || decision == nil || decision.Outcome != "held" || decision.Rule == nil ||
			decision.PolicyID != policyID || decision.Rule.PolicyID != policyID || decision.Rule.Scope != scope ||
			decision.Rule.Currency != rule.Currency || !decision.Rule.WindowStart.Equal(rule.WindowStart) || !decision.Rule.WindowEnd.Equal(rule.WindowEnd) {
			return journalError(seam.CodeProtocolUnqualified, "policy_ruling_money_scope_mismatch", "Raise must edit the exact held money rule, currency and window.")
		}
		if rule.Enabled {
			comparison, valid := seam.CompareMoneyAmounts(rule.LimitAmount, decision.Rule.LimitAmount)
			if !valid || comparison <= 0 {
				return journalError(seam.CodeProtocolUnqualified, "policy_ruling_money_not_raised", "Raise must increase the exact held money ceiling or disable it.")
			}
		}
	}
	return nil
}
