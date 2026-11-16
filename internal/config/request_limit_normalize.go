package config

import (
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// normalizeRequestLimits preserves stored operator values while turning legacy
// binding scopes into stable route/model coordinates and naming unusable rows.
func normalizeRequestLimits(c Config) ([]seam.RequestLimitRule, bool) {
	rules := append([]seam.RequestLimitRule(nil), c.RequestLimits...)
	changed := false
	seen := make(map[string]bool, len(rules))
	bindings := make(map[string][]catalog.ModelBinding, len(c.Bindings))
	for _, binding := range c.Bindings {
		id := string(binding.Coordinate.ModelBindingID)
		bindings[id] = append(bindings[id], binding)
	}
	for i := range rules {
		rule := &rules[i]
		priorScope, priorReason := rule.Scope, rule.InactiveReason
		reason := ""
		if strings.TrimSpace(rule.PolicyID) == "" {
			reason = "invalid_window"
		} else if seen[rule.PolicyID] {
			reason = "duplicate_policy_id"
		} else {
			seen[rule.PolicyID] = true
		}
		if reason == "" && rule.Scope.ModelBindingID != "" {
			matches := bindings[rule.Scope.ModelBindingID]
			if len(matches) != 1 {
				reason = "binding_unresolved"
			} else {
				coord := matches[0].Coordinate
				metadata, err := BindingMetadata(c, coord)
				if err != nil || (rule.Scope.AccountID != "" && rule.Scope.AccountID != string(coord.AccountID)) ||
					(rule.Scope.RouteInstanceID != "" && rule.Scope.RouteInstanceID != string(coord.RouteInstanceID)) ||
					(rule.Scope.BillingLaneID != "" && rule.Scope.BillingLaneID != metadata.BillingLaneID) ||
					(rule.Scope.IntendedClass != "" && rule.Scope.IntendedClass != metadata.IntendedClass) {
					reason = "binding_unresolved"
				} else {
					rule.Scope = seam.RequestLimitScope{AccountID: string(coord.AccountID), RouteInstanceID: string(coord.RouteInstanceID),
						VendorModelID: coord.VendorModelID, ExecutionMode: coord.ExecutionMode,
						BillingLaneID: metadata.BillingLaneID, IntendedClass: metadata.IntendedClass}
				}
			}
		}
		if reason == "" && !routePolicyScope(rule.Scope) {
			reason = "route_missing"
		}
		if reason == "" && !routePolicyTargetValid(c, rule.Scope) {
			reason = "route_missing"
		}
		_, startOffset := rule.WindowStart.Zone()
		_, endOffset := rule.WindowEnd.Zone()
		if reason == "" && (rule.RequestLimit < 0 || rule.WindowStart.IsZero() || rule.WindowEnd.IsZero() ||
			startOffset != 0 || endOffset != 0 || !rule.WindowEnd.After(rule.WindowStart)) {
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
				!requestLimitWindowsOverlap(left.WindowStart, left.WindowEnd, right.WindowStart, right.WindowEnd) {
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

func validateAuthoredRequestLimit(c Config, rule seam.RequestLimitRule) error {
	savedTarget := false
	for _, current := range c.RequestLimits {
		if current.PolicyID == rule.PolicyID && current.Scope == rule.Scope {
			savedTarget = true
		}
	}
	if strings.TrimSpace(rule.PolicyID) == "" || ((rule.Enabled || !savedTarget) &&
		(rule.Scope.ModelBindingID != "" || !routePolicyScope(rule.Scope) || !routePolicyTargetValid(c, rule.Scope))) {
		return invalidPolicy("Choose an active route and model coordinate for the request limit.")
	}
	_, startOffset := rule.WindowStart.Zone()
	_, endOffset := rule.WindowEnd.Zone()
	if rule.RequestLimit < 0 || rule.WindowStart.IsZero() || rule.WindowEnd.IsZero() || startOffset != 0 ||
		endOffset != 0 || !rule.WindowEnd.After(rule.WindowStart) {
		return invalidPolicy("Use a nonnegative request limit and a positive UTC period.")
	}
	if !seam.ValidCeilingPeriod(rule.Period) {
		return invalidPolicy(periodRefusal)
	}
	if rule.Enabled {
		for _, current := range c.RequestLimits {
			if current.PolicyID != rule.PolicyID && current.Enabled && current.Scope == rule.Scope &&
				validRequestLimitWindow(current) &&
				requestLimitWindowsOverlap(rule.WindowStart, rule.WindowEnd, current.WindowStart, current.WindowEnd) {
				return invalidPolicy("Enabled request-count windows for the same scope cannot overlap.")
			}
		}
	}
	return nil
}

func validRequestLimitWindow(rule seam.RequestLimitRule) bool {
	_, startOffset := rule.WindowStart.Zone()
	_, endOffset := rule.WindowEnd.Zone()
	return rule.RequestLimit >= 0 && !rule.WindowStart.IsZero() && !rule.WindowEnd.IsZero() &&
		startOffset == 0 && endOffset == 0 && rule.WindowEnd.After(rule.WindowStart)
}

// periodRefusal is the one line every ceiling form shows for a period it
// cannot repeat on.
const periodRefusal = "Choose how often the ceiling starts again: once, every day, every week or every month."

func requestLimitWindowsOverlap(startA, endA, startB, endB time.Time) bool {
	return startA.Before(endB) && startB.Before(endA)
}
