package usage

import "github.com/jeffpierce/gormlin/internal/seam"

type policyRuleKey struct {
	time     bool
	money    bool
	policyID string
}

// overlayPolicyAuthorization copies accepted rules, then replaces only rules
// named by validated per-policy receipts. The accepted snapshot remains the
// authority for every rule that the authorization did not name.
func overlayPolicyAuthorization(a seam.UsageAttribution, acceptedCount []seam.RequestLimitRule, acceptedTime []seam.TimeLimitRule, acceptedMoney []seam.MoneyLimitRule, auth *seam.PolicyAdmissionAuthorization) ([]seam.RequestLimitRule, []seam.TimeLimitRule, []seam.MoneyLimitRule, map[policyRuleKey]seam.ConfigRevision, string) {
	counts := append([]seam.RequestLimitRule(nil), acceptedCount...)
	times := append([]seam.TimeLimitRule(nil), acceptedTime...)
	money := append([]seam.MoneyLimitRule(nil), acceptedMoney...)
	revisions := map[policyRuleKey]seam.ConfigRevision{}
	fail := func(reason string) ([]seam.RequestLimitRule, []seam.TimeLimitRule, []seam.MoneyLimitRule, map[policyRuleKey]seam.ConfigRevision, string) {
		originalCounts, originalTimes := acceptedCopies(acceptedCount, acceptedTime)
		return originalCounts, originalTimes, append([]seam.MoneyLimitRule(nil), acceptedMoney...), map[policyRuleKey]seam.ConfigRevision{}, reason
	}
	if auth == nil {
		return counts, times, money, revisions, ""
	}
	if auth.SourceParkID == "" || auth.RulingCommandID == "" || auth.BoundaryDigest == "" {
		return fail("authorization_identity_unqualified")
	}
	if auth.SendOnce {
		if auth.Action != seam.PolicyParkSendOnce || !auth.ConsumesGrant {
			return fail("authorization_action_unqualified")
		}
	} else if auth.Action != seam.PolicyParkRaise && (auth.ConsumesGrant || auth.Action != seam.PolicyParkSendOnce) {
		return fail("authorization_action_unqualified")
	}
	seen := map[policyRuleKey]bool{}
	for _, override := range auth.Overrides {
		if override.RulingCommandID == "" || override.ConfigCommandID == "" || override.ConfigRevision.IsZero() {
			return fail("authorization_override_unqualified")
		}
		if auth.Action != seam.PolicyParkRaise && auth.Action != seam.PolicyParkSendOnce {
			return fail("authorization_override_action_unqualified")
		}
		kinds := 0
		if override.CountRule != nil {
			kinds++
		}
		if override.TimeRule != nil {
			kinds++
		}
		if override.MoneyRule != nil {
			kinds++
		}
		if kinds != 1 {
			return fail("authorization_override_ambiguous")
		}
		key := policyRuleKey{}
		if override.CountRule != nil {
			key.policyID = override.CountRule.PolicyID
		} else if override.TimeRule != nil {
			key.time, key.policyID = true, override.TimeRule.PolicyID
		} else {
			key.money, key.policyID = true, override.MoneyRule.PolicyID
		}
		if key.policyID == "" || seen[key] {
			return fail("authorization_override_duplicate_or_unidentified")
		}
		seen[key] = true
		if override.CountRule != nil {
			if !seam.UsageMatchesPolicyScope(a, override.CountRule.Scope) {
				return fail("authorization_override_scope_mismatch")
			}
			found := -1
			for i := range acceptedCount {
				if acceptedCount[i].PolicyID == key.policyID && acceptedCount[i].Scope == override.CountRule.Scope && seam.UsageMatchesPolicyScope(a, acceptedCount[i].Scope) {
					if found != -1 {
						return fail("authorization_override_source_ambiguous")
					}
					found = i
				}
			}
			if found == -1 {
				return fail("authorization_override_source_missing")
			}
			rule := *override.CountRule
			counts[found] = rule
		} else if override.TimeRule != nil {
			if !seam.UsageMatchesPolicyScope(a, override.TimeRule.Scope) {
				return fail("authorization_override_scope_mismatch")
			}
			found := -1
			for i := range acceptedTime {
				if acceptedTime[i].PolicyID == key.policyID && acceptedTime[i].Scope == override.TimeRule.Scope && seam.UsageMatchesPolicyScope(a, acceptedTime[i].Scope) {
					if found != -1 {
						return fail("authorization_override_source_ambiguous")
					}
					found = i
				}
			}
			if found == -1 {
				return fail("authorization_override_source_missing")
			}
			rule := *override.TimeRule
			times[found] = rule
		} else {
			rule := *override.MoneyRule
			if !seam.UsageMatchesPolicyScope(a, rule.Scope) {
				return fail("authorization_override_scope_mismatch")
			}
			found := -1
			for i := range acceptedMoney {
				old := acceptedMoney[i]
				if old.PolicyID == rule.PolicyID && old.Scope == rule.Scope && old.Currency == rule.Currency && old.WindowStart.Equal(rule.WindowStart) && old.WindowEnd.Equal(rule.WindowEnd) {
					if found != -1 {
						return fail("authorization_override_source_ambiguous")
					}
					found = i
				}
			}
			if found == -1 {
				return fail("authorization_override_source_missing")
			}
			money[found] = rule
		}
		revisions[key] = override.ConfigRevision
	}
	return counts, times, money, revisions, ""
}

func acceptedCopies(counts []seam.RequestLimitRule, times []seam.TimeLimitRule) ([]seam.RequestLimitRule, []seam.TimeLimitRule) {
	return append([]seam.RequestLimitRule(nil), counts...), append([]seam.TimeLimitRule(nil), times...)
}

func authorizedRuleRevision(revisions map[policyRuleKey]seam.ConfigRevision, isTime bool, policyID string, fallback seam.ConfigRevision) seam.ConfigRevision {
	if revision, ok := revisions[policyRuleKey{time: isTime, policyID: policyID}]; ok {
		return revision
	}
	return fallback
}

func validSendOnce(auth *seam.PolicyAdmissionAuthorization, invalidReason string) bool {
	return invalidReason == "" && auth != nil && auth.ConsumesGrant && auth.SendOnce && auth.Action == seam.PolicyParkSendOnce &&
		auth.SourceParkID != "" && auth.RulingCommandID != "" && auth.BoundaryDigest != ""
}
