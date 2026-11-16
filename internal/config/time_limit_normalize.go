package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func normalizeTimeLimits(c Config) ([]seam.TimeLimitRule, bool) {
	rules := append([]seam.TimeLimitRule(nil), c.TimeLimits...)
	changed := false
	seen := make(map[string]bool, len(rules))
	bindings := make(map[string][]catalog.ModelBinding, len(c.Bindings))
	for _, binding := range c.Bindings {
		bindings[string(binding.Coordinate.ModelBindingID)] = append(bindings[string(binding.Coordinate.ModelBindingID)], binding)
	}
	for i := range rules {
		rule := &rules[i]
		priorScope, priorReason := rule.Scope, rule.InactiveReason
		reason := ""
		switch {
		case strings.TrimSpace(rule.PolicyID) == "":
			reason = "invalid_window"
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
			reason = "route_missing"
		}
		if reason == "" && !routePolicyTargetValid(c, rule.Scope) {
			reason = "route_missing"
		}
		if reason == "" && !validTimeLimitWindow(*rule) {
			reason = "invalid_window"
		}
		if reason == "" && !seam.ValidCeilingPeriod(rule.Period) {
			reason = "invalid_period"
		}
		if reason == "" && rule.Enabled && priorReason == "overlapping_window" {
			reason = priorReason
		}
		if reason == "" {
			rule.WindowStart, rule.WindowEnd = rule.WindowStart.UTC(), rule.WindowEnd.UTC()
		}
		rule.InactiveReason = reason
		if priorScope != rule.Scope || priorReason != rule.InactiveReason {
			changed = true
		}
	}
	eligible := make([]bool, len(rules))
	for i := range rules {
		eligible[i] = rules[i].Enabled && (rules[i].InactiveReason == "" || rules[i].InactiveReason == "overlapping_window")
	}
	conflicted := make([]bool, len(rules))
	for i := range rules {
		left := rules[i]
		if !eligible[i] {
			continue
		}
		for j := i + 1; j < len(rules); j++ {
			right := rules[j]
			if !eligible[j] || left.Scope != right.Scope ||
				!timeWindowsOverlap(left.WindowStart, left.WindowEnd, right.WindowStart, right.WindowEnd) {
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
		if rules[i].InactiveReason != reason {
			rules[i].InactiveReason = reason
			changed = true
		}
	}
	return rules, changed
}

func normalizeLegacyTimeScope(c Config, scope seam.RequestLimitScope, bindings map[string][]catalog.ModelBinding) (seam.RequestLimitScope, bool) {
	matches := bindings[scope.ModelBindingID]
	if len(matches) != 1 {
		return scope, false
	}
	coord := matches[0].Coordinate
	metadata, err := BindingMetadata(c, coord)
	if err != nil || (scope.AccountID != "" && scope.AccountID != string(coord.AccountID)) ||
		(scope.RouteInstanceID != "" && scope.RouteInstanceID != string(coord.RouteInstanceID)) ||
		(scope.BillingLaneID != "" && scope.BillingLaneID != metadata.BillingLaneID) ||
		(scope.IntendedClass != "" && scope.IntendedClass != metadata.IntendedClass) {
		return scope, false
	}
	return seam.RequestLimitScope{AccountID: string(coord.AccountID), RouteInstanceID: string(coord.RouteInstanceID),
		VendorModelID: coord.VendorModelID, ExecutionMode: coord.ExecutionMode,
		BillingLaneID: metadata.BillingLaneID, IntendedClass: metadata.IntendedClass}, true
}

func validateAuthoredTimeLimit(c Config, rule seam.TimeLimitRule) error {
	if strings.TrimSpace(rule.PolicyID) == "" || !validTimeLimitWindow(rule) {
		return invalidTimePolicy("Choose a complete route/model scope and a nonnegative limit with a positive UTC window.")
	}
	if !seam.ValidCeilingPeriod(rule.Period) {
		return invalidTimePolicy(periodRefusal)
	}
	completeScope := routePolicyScope(rule.Scope)
	if !completeScope {
		if rule.Enabled || !sameUnavailableTimeTarget(c.TimeLimits, rule) {
			return invalidTimePolicy("Choose a complete route/model scope, or disable an existing rule for its saved target.")
		}
	}
	targetValid := completeScope && routePolicyTargetValid(c, rule.Scope)
	if !targetValid {
		if rule.Enabled || !sameUnavailableTimeTarget(c.TimeLimits, rule) {
			return invalidTimePolicy("Choose an available route/model target, or disable an existing rule for its saved target.")
		}
	}
	if rule.Enabled {
		for _, current := range c.TimeLimits {
			if current.PolicyID != rule.PolicyID && current.Enabled && current.Scope == rule.Scope &&
				validTimeLimitWindow(current) && timeWindowsOverlap(rule.WindowStart, rule.WindowEnd, current.WindowStart, current.WindowEnd) {
				return invalidTimePolicy("Enabled elapsed-time windows for the same scope cannot overlap.")
			}
		}
	}
	return nil
}

func sameUnavailableTimeTarget(rules []seam.TimeLimitRule, rule seam.TimeLimitRule) bool {
	for _, current := range rules {
		if current.PolicyID == rule.PolicyID {
			return current.Scope == rule.Scope
		}
	}
	return false
}

func applyTimeLimitPatch(c Config, rule seam.TimeLimitRule) (Config, error) {
	if err := validateAuthoredTimeLimit(c, rule); err != nil {
		return Config{}, err
	}
	c = cloneConfig(c)
	rule.InactiveReason = ""
	for i := range c.TimeLimits {
		if c.TimeLimits[i].PolicyID == rule.PolicyID {
			c.TimeLimits[i] = rule
			return c, nil
		}
	}
	c.TimeLimits = append(c.TimeLimits, rule)
	return c, nil
}

func validTimeLimitWindow(rule seam.TimeLimitRule) bool {
	_, startOffset := rule.WindowStart.Zone()
	_, endOffset := rule.WindowEnd.Zone()
	return rule.LimitMilliseconds >= 0 && !rule.WindowStart.IsZero() && !rule.WindowEnd.IsZero() &&
		startOffset == 0 && endOffset == 0 && rule.WindowEnd.After(rule.WindowStart)
}

func timeWindowsOverlap(startA, endA, startB, endB time.Time) bool {
	return startA.Before(endB) && startB.Before(endA)
}

func invalidTimePolicy(message string) error {
	return configError(seam.CodeConfigInvalid, "invalid_time_policy", message)
}

func timeLimitShapeError(rules []seam.TimeLimitRule) error {
	seen := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		if strings.TrimSpace(rule.PolicyID) == "" {
			return fmt.Errorf("each time limit needs a policy_id")
		}
		if _, duplicate := seen[rule.PolicyID]; duplicate {
			return fmt.Errorf("time limit policy_id %q is named twice", rule.PolicyID)
		}
		seen[rule.PolicyID] = struct{}{}
		if !validTimeLimitWindow(rule) {
			return fmt.Errorf("time limit %q needs a nonnegative limit and a positive UTC window", rule.PolicyID)
		}
	}
	return nil
}
