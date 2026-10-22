package usage

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// selectCountPolicyRule never turns an applicable unusable rule into a claim
// that no policy was configured. Disabled and known outside-window rows do not
// taint a different applicable rule. Overlap is unavailable, not a tighter limit
// invented by choosing one of two conflicting operator records.
func selectCountPolicyRule(a seam.UsageAttribution, rules []seam.RequestLimitRule, now time.Time) (*seam.RequestLimitRule, bool, string) {
	var selected *seam.RequestLimitRule
	configured := false
	for i := range rules {
		rule := rules[i]
		if !sameScope(a, rule.Scope) {
			continue
		}
		configured = true
		if !rule.Enabled {
			continue
		}
		_, startOffset := rule.WindowStart.Zone()
		_, endOffset := rule.WindowEnd.Zone()
		if rule.WindowStart.IsZero() || rule.WindowEnd.IsZero() || startOffset != 0 || endOffset != 0 ||
			!rule.WindowStart.Before(rule.WindowEnd) {
			return &rule, true, "request_rule_window_invalid"
		}
		if now.Before(rule.WindowStart) || !now.Before(rule.WindowEnd) {
			continue
		}
		if rule.InactiveReason != "" || rule.PolicyID == "" || rule.RequestLimit < 0 {
			return &rule, true, "applicable_request_rule_unavailable"
		}
		if selected != nil {
			return &rule, true, "applicable_request_rules_overlap"
		}
		copyRule := rule
		selected = &copyRule
	}
	return selected, configured, ""
}
