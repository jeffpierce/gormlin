package conversation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func policyRulingCommandDigest(principal seam.OpaqueID, command seam.PolicyParkRulingCommand) (string, []byte, error) {
	canonical := struct {
		PrincipalID seam.OpaqueID         `json:"principal_id"`
		CommandID   seam.OpaqueID         `json:"command_id"`
		ParkID      seam.OpaqueID         `json:"park_id"`
		Action      seam.PolicyParkAction `json:"action"`
		Raise       *seam.ConfigPatch     `json:"raise,omitempty"`
	}{principal, command.CommandID, command.ParkID, command.Action, command.Raise}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256(raw)
	commandRaw, err := json.Marshal(command)
	if err != nil {
		return "", nil, err
	}
	return hex.EncodeToString(sum[:]), commandRaw, nil
}

func validatePolicyRulingCommand(command seam.PolicyParkRulingCommand) error {
	switch command.Action {
	case seam.PolicyParkSendOnce, seam.PolicyParkCancel:
		if command.Raise != nil {
			return journalError(seam.CodeProtocolUnqualified, "policy_ruling_unexpected_raise", "The policy park ruling is invalid.")
		}
	case seam.PolicyParkRaise:
		if command.Raise == nil || !exactlyOneRulingPatch(*command.Raise) {
			return journalError(seam.CodeProtocolUnqualified, "policy_ruling_raise_shape", "Raise must contain exactly one typed ceiling rule.")
		}
		rules := 0
		for _, present := range []bool{command.Raise.RequestLimit != nil, command.Raise.TimeLimit != nil, command.Raise.MoneyLimit != nil} {
			if present {
				rules++
			}
		}
		if rules != 1 {
			return journalError(seam.CodeProtocolUnqualified, "policy_ruling_raise_rule", "Raise must select one typed count, elapsed-time or money rule.")
		}
	default:
		return journalError(seam.CodeProtocolUnqualified, "policy_ruling_action_invalid", "The policy park ruling action is invalid.")
	}
	return nil
}

func exactlyOneRulingPatch(p seam.ConfigPatch) bool {
	count := 0
	for _, present := range []bool{p.ExecRuntimes != nil, p.Composer != nil, p.RequestLimit != nil, p.TimeLimit != nil, p.MoneyLimit != nil,
		p.DebugModules != nil, p.SkillsDirectories != nil, p.StandingAgent != nil, p.General != nil, p.PalaceToolFace != nil,
		p.PalaceToolFaces != nil, p.PalaceSimilarity != nil, p.PalaceProfiles != nil, p.MCPServers != nil, p.AccountShortname != nil,
		p.AccountFullInputWindow != nil, p.AccountImageGeneration != nil} {
		if present {
			count++
		}
	}
	return count == 1
}

func validatePolicyRulingRaise(patch *seam.ConfigPatch, view seam.UsageAttemptView) error {
	if patch == nil || !exactlyOneRulingPatch(*patch) {
		return journalError(seam.CodeProtocolUnqualified, "policy_ruling_raise_shape", "Raise must contain exactly one typed ceiling rule.")
	}
	var policyID string
	var scope seam.RequestLimitScope
	if patch.RequestLimit != nil {
		policyID, scope = patch.RequestLimit.PolicyID, patch.RequestLimit.Scope
		if view.PolicyDecision == nil || view.PolicyDecision.Outcome != "held" || view.PolicyDecision.Rule == nil ||
			view.PolicyDecision.PolicyID != policyID || view.PolicyDecision.Rule.PolicyID != policyID || view.PolicyDecision.Rule.Scope != scope {
			return journalError(seam.CodeProtocolUnqualified, "policy_ruling_count_scope_mismatch", "Raise must edit the exact held request rule.")
		}
	} else if patch.TimeLimit != nil {
		policyID, scope = patch.TimeLimit.PolicyID, patch.TimeLimit.Scope
		if view.TimePolicyDecision == nil || view.TimePolicyDecision.Outcome != "held" || view.TimePolicyDecision.Rule == nil ||
			view.TimePolicyDecision.PolicyID != policyID || view.TimePolicyDecision.Rule.PolicyID != policyID || view.TimePolicyDecision.Rule.Scope != scope {
			return journalError(seam.CodeProtocolUnqualified, "policy_ruling_time_scope_mismatch", "Raise must edit the exact held elapsed-time rule.")
		}
	} else if patch.MoneyLimit != nil {
		rule := patch.MoneyLimit
		policyID, scope = rule.PolicyID, rule.Scope
		decision := view.MoneyPolicyDecision
		if decision == nil || decision.Outcome != "held" || decision.Rule == nil ||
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
	} else {
		return journalError(seam.CodeProtocolUnqualified, "policy_ruling_raise_rule", "Raise must select one typed ceiling rule.")
	}
	if policyID == "" || scope == (seam.RequestLimitScope{}) {
		return journalError(seam.CodeProtocolUnqualified, "policy_ruling_raise_identity", "Raise must name the exact held policy rule.")
	}
	return nil
}
