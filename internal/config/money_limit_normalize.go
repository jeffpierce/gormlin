package config

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func normalizeMoneyLimits(c Config) ([]seam.MoneyLimitRule, bool) {
	rules := append([]seam.MoneyLimitRule(nil), c.MoneyLimits...)
	changed := false
	seen := make(map[string]bool, len(rules))
	bindings := make(map[string][]catalog.ModelBinding, len(c.Bindings))
	for _, binding := range c.Bindings {
		bindings[string(binding.Coordinate.ModelBindingID)] = append(bindings[string(binding.Coordinate.ModelBindingID)], binding)
	}
	eligible := make([]bool, len(rules))
	for i := range rules {
		rule := &rules[i]
		priorScope, priorReason := rule.Scope, rule.InactiveReason
		reason := ""
		switch {
		case strings.TrimSpace(rule.PolicyID) == "":
			reason = "invalid_rule"
		case seen[rule.PolicyID]:
			reason = "duplicate_policy_id"
		default:
			seen[rule.PolicyID] = true
		}
		if reason == "" && rule.Scope.ModelBindingID != "" {
			scope, ok := normalizeLegacyTimeScope(c, rule.Scope, bindings)
			if !ok {
				reason = "binding_unresolved"
			} else {
				rule.Scope = scope
			}
		}
		if reason == "" && !routePolicyScope(rule.Scope) {
			reason = "scope_incomplete"
		}
		if reason == "" && !routePolicyTargetValid(c, rule.Scope) {
			reason = "route_missing"
		}
		if reason == "" && !seam.ValidMoneyCurrency(rule.Currency) {
			reason = "invalid_currency"
		}
		if reason == "" && !seam.ValidMoneyAmount(rule.LimitAmount) {
			reason = "invalid_amount"
		}
		if reason == "" && !validMoneyLimitWindow(*rule) {
			reason = "invalid_window"
		}
		if reason == "" && !seam.ValidCeilingPeriod(rule.Period) {
			reason = "invalid_period"
		}
		if reason == "" {
			metadata, err := routePolicyMetadata(c, rule.Scope)
			if err != nil {
				reason = "route_missing"
			} else if !seam.PricedPerToken(metadata.VendorID, metadata.IntendedClass) {
				// A money ceiling needs a lane priced per token (seam.PricedPerToken).
				reason = "not_metered_api"
			}
			rule.WindowStart, rule.WindowEnd = rule.WindowStart.UTC(), rule.WindowEnd.UTC()
		}
		rule.InactiveReason = reason
		eligible[i] = rule.Enabled && (rule.InactiveReason == "" || rule.InactiveReason == "not_metered_api") && routePolicyScope(rule.Scope) &&
			seam.ValidMoneyCurrency(rule.Currency) && seam.ValidMoneyAmount(rule.LimitAmount) && validMoneyLimitWindow(*rule)
		if priorScope != rule.Scope || priorReason != rule.InactiveReason {
			changed = true
		}
	}
	conflicted := make([]bool, len(rules))
	for i := range rules {
		if !eligible[i] {
			continue
		}
		for j := i + 1; j < len(rules); j++ {
			if !eligible[j] || rules[i].Scope != rules[j].Scope || rules[i].Currency != rules[j].Currency ||
				!timeWindowsOverlap(rules[i].WindowStart, rules[i].WindowEnd, rules[j].WindowStart, rules[j].WindowEnd) {
				continue
			}
			conflicted[i], conflicted[j] = true, true
		}
	}
	for i := range rules {
		if !eligible[i] {
			continue
		}
		reason := ""
		if conflicted[i] {
			reason = "overlapping_window"
		}
		if rules[i].InactiveReason == "not_metered_api" && reason == "" {
			reason = "not_metered_api"
		}
		if rules[i].InactiveReason != reason {
			rules[i].InactiveReason = reason
			changed = true
		}
	}
	return rules, changed
}

func validateAuthoredMoneyLimit(c Config, rule seam.MoneyLimitRule) error {
	if strings.TrimSpace(rule.PolicyID) == "" || !seam.ValidMoneyAmount(rule.LimitAmount) ||
		!seam.ValidMoneyCurrency(rule.Currency) || !validMoneyLimitWindow(rule) {
		return invalidMoneyPolicy("Choose a policy ID, nonnegative decimal amount, uppercase currency and positive UTC window.")
	}
	if !seam.ValidCeilingPeriod(rule.Period) {
		return invalidMoneyPolicy(periodRefusal)
	}
	completeScope := routePolicyScope(rule.Scope)
	if !completeScope && (rule.Enabled || !sameUnavailableMoneyTarget(c.MoneyLimits, rule)) {
		return invalidMoneyPolicy("Choose a complete route/model scope, or disable an existing rule for its saved target.")
	}
	targetValid := completeScope && routePolicyTargetValid(c, rule.Scope)
	if !targetValid && (rule.Enabled || !sameUnavailableMoneyTarget(c.MoneyLimits, rule)) {
		return invalidMoneyPolicy("Choose an available route/model target, or disable an existing rule for its saved target.")
	}
	if rule.Enabled {
		for _, current := range c.MoneyLimits {
			if current.PolicyID != rule.PolicyID && current.Enabled && current.Scope == rule.Scope && current.Currency == rule.Currency &&
				validMoneyLimitWindow(current) && timeWindowsOverlap(rule.WindowStart, rule.WindowEnd, current.WindowStart, current.WindowEnd) {
				return invalidMoneyPolicy("Enabled money windows for the same scope and currency cannot overlap.")
			}
		}
	}
	return nil
}

func sameUnavailableMoneyTarget(rules []seam.MoneyLimitRule, rule seam.MoneyLimitRule) bool {
	for _, current := range rules {
		if current.PolicyID == rule.PolicyID {
			return current.Scope == rule.Scope
		}
	}
	return false
}

func applyMoneyLimitPatch(c Config, rule seam.MoneyLimitRule) (Config, error) {
	if err := validateAuthoredMoneyLimit(c, rule); err != nil {
		return Config{}, err
	}
	c = cloneConfig(c)
	rule.InactiveReason = ""
	for i := range c.MoneyLimits {
		if c.MoneyLimits[i].PolicyID == rule.PolicyID {
			c.MoneyLimits[i] = rule
			return c, nil
		}
	}
	c.MoneyLimits = append(c.MoneyLimits, rule)
	return c, nil
}

func validMoneyLimitWindow(rule seam.MoneyLimitRule) bool {
	_, startOffset := rule.WindowStart.Zone()
	_, endOffset := rule.WindowEnd.Zone()
	return !rule.WindowStart.IsZero() && !rule.WindowEnd.IsZero() && startOffset == 0 && endOffset == 0 && rule.WindowEnd.After(rule.WindowStart)
}

func moneyLimitShapeError(rules []seam.MoneyLimitRule) error {
	seen := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		if strings.TrimSpace(rule.PolicyID) == "" {
			return fmt.Errorf("each money limit needs a policy_id")
		}
		if _, duplicate := seen[rule.PolicyID]; duplicate {
			return fmt.Errorf("money limit policy_id %q is named twice", rule.PolicyID)
		}
		seen[rule.PolicyID] = struct{}{}
		if !seam.ValidMoneyAmount(rule.LimitAmount) || !seam.ValidMoneyCurrency(rule.Currency) || !validMoneyLimitWindow(rule) {
			return fmt.Errorf("money limit %q needs a finite nonnegative decimal, uppercase currency and positive UTC window", rule.PolicyID)
		}
	}
	return nil
}

func invalidMoneyPolicy(message string) error {
	return configError(seam.CodeConfigInvalid, "invalid_money_policy", message)
}
