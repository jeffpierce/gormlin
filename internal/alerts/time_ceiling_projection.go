package alerts

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func projectTimeCeiling(ctx context.Context, policy seam.RequestPolicyReader, rules []seam.TimeLimitRule,
	scope seam.RequestLimitScope, asOf time.Time) (*seam.TimeLimitRule, *seam.TimePolicySummary, string) {
	var applicable []seam.TimeLimitRule
	for i := range rules {
		rule := rules[i]
		if !sameScope(rule.Scope, scope) || !rule.Enabled {
			continue
		}
		if rule.WindowStart.IsZero() || rule.WindowEnd.IsZero() || !rule.WindowEnd.After(rule.WindowStart) {
			return nil, nil, "The saved elapsed-time window is unqualified."
		}
		// Known future or past windows do not make this current projection
		// unobserved, even when a retained row carries an obsolete inactive reason.
		if asOf.Before(rule.WindowStart) || !asOf.Before(rule.WindowEnd) {
			continue
		}
		applicable = append(applicable, rule)
	}
	if len(applicable) == 0 {
		return nil, nil, ""
	}
	if len(applicable) != 1 {
		return nil, nil, "More than one enabled elapsed-time rule applies to this exact lane and window."
	}
	rule := applicable[0]
	if rule.InactiveReason != "" {
		return &rule, nil, "The saved elapsed-time rule is inactive: " + rule.InactiveReason
	}
	if policy == nil {
		return &rule, nil, "Elapsed-time measurement authority is unavailable."
	}
	reader, ok := policy.(seam.TimePolicyReader)
	if !ok {
		return &rule, nil, "Elapsed-time measurement authority is unavailable."
	}
	// The row measures the rule's current period (seam.CeilingPeriodAt).
	query := rule.PeriodQuery(asOf)
	summary, err := reader.TimePolicySummary(ctx, query)
	if err != nil {
		return &rule, nil, "Elapsed-time measurement is unavailable for this rule."
	}
	if !sameScope(summary.Scope, rule.Scope) || !summary.WindowStart.Equal(query.WindowStart) || !summary.WindowEnd.Equal(query.WindowEnd) {
		return &rule, nil, "Elapsed-time measurement did not match the saved rule window."
	}
	return &rule, &summary, ""
}
