package config

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RaisedPolicyRule reads back the rule a Raise ruling's applied settings edit
// left in the live configuration, stamped with the live revision. The ruling
// calls it right after the edit applied. If another edit of the same rule
// landed in between, that newer setting is the operator's and is what the held
// turn continues under. A limit edit replaces the first rule with its policy
// ID, so that is the one read back.
func (a *Authority) RaisedPolicyRule(patch seam.ConfigPatch) (seam.PolicyRuleOverride, error) {
	live, err := a.activeSnapshot()
	if err != nil {
		return seam.PolicyRuleOverride{}, err
	}
	out := seam.PolicyRuleOverride{ConfigRevision: seam.ConfigRevisionInt(int64(live.Revision))}
	switch {
	case patch.RequestLimit != nil:
		out.CountRule = firstPolicyRule(live.Config.RequestLimits, func(r seam.RequestLimitRule) bool { return r.PolicyID == patch.RequestLimit.PolicyID })
	case patch.TimeLimit != nil:
		out.TimeRule = firstPolicyRule(live.Config.TimeLimits, func(r seam.TimeLimitRule) bool { return r.PolicyID == patch.TimeLimit.PolicyID })
	case patch.MoneyLimit != nil:
		out.MoneyRule = firstPolicyRule(live.Config.MoneyLimits, func(r seam.MoneyLimitRule) bool { return r.PolicyID == patch.MoneyLimit.PolicyID })
	}
	if out.CountRule == nil && out.TimeRule == nil && out.MoneyRule == nil {
		a.log.Warn("raised policy rule not in live settings", "effect", "the held turn was not resumed", "module", "config", "revision", live.Revision,
			"count_rule", patch.RequestLimit != nil, "time_rule", patch.TimeLimit != nil, "money_rule", patch.MoneyLimit != nil)
		return seam.PolicyRuleOverride{}, configError(seam.CodePolicyUnavailable, "policy_ruling_raised_rule_missing",
			"The raised limit is not in the saved settings, so the held turn was not resumed.")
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
