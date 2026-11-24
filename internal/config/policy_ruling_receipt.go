package config

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RaisedPolicyRules reads every edited rule from one live settings snapshot.
// If a newer edit of the same rule landed, the held turn uses that rule.
func (a *Authority) RaisedPolicyRules(patch seam.ConfigPatch) ([]seam.PolicyRuleOverride, error) {
	live, err := a.activeSnapshot()
	if err != nil {
		return nil, err
	}
	revision := seam.ConfigRevisionInt(int64(live.Revision))
	missing := func(policyID string) ([]seam.PolicyRuleOverride, error) {
		a.log.Warn("raised policy rule not in live settings", "module", "config", "revision", live.Revision, "policy_id", policyID,
			"effect", "held_turn_not_resumed")
		return nil, configError(seam.CodePolicyUnavailable, "policy_ruling_raised_rule_missing",
			"A raised ceiling is missing from saved settings. The request is still parked.")
	}
	var out []seam.PolicyRuleOverride
	if patch.RequestLimit != nil {
		rule := firstPolicyRule(live.Config.RequestLimits, func(r seam.RequestLimitRule) bool { return r.PolicyID == patch.RequestLimit.PolicyID })
		if rule == nil {
			return missing(patch.RequestLimit.PolicyID)
		}
		out = append(out, seam.PolicyRuleOverride{ConfigRevision: revision, CountRule: rule})
	}
	if patch.TimeLimit != nil {
		rule := firstPolicyRule(live.Config.TimeLimits, func(r seam.TimeLimitRule) bool { return r.PolicyID == patch.TimeLimit.PolicyID })
		if rule == nil {
			return missing(patch.TimeLimit.PolicyID)
		}
		out = append(out, seam.PolicyRuleOverride{ConfigRevision: revision, TimeRule: rule})
	}
	if patch.MoneyLimit != nil {
		rule := firstPolicyRule(live.Config.MoneyLimits, func(r seam.MoneyLimitRule) bool { return r.PolicyID == patch.MoneyLimit.PolicyID })
		if rule == nil {
			return missing(patch.MoneyLimit.PolicyID)
		}
		out = append(out, seam.PolicyRuleOverride{ConfigRevision: revision, MoneyRule: rule})
	}
	return out, nil
}

func firstPolicyRule[T any](rules []T, match func(T) bool) *T {
	for _, rule := range rules {
		if match(rule) {
			return &rule
		}
	}
	return nil
}
