package alerts

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func projectMoneyCeiling(ctx context.Context, reader seam.MoneyPolicyReader, rules []seam.MoneyLimitRule,
	scope seam.RequestLimitScope, asOf time.Time) ([]seam.AlertMoneyCeiling, string) {
	var applicable []seam.MoneyLimitRule
	for _, rule := range rules {
		if !sameScope(rule.Scope, scope) || !rule.Enabled {
			continue
		}
		if rule.WindowStart.IsZero() || rule.WindowEnd.IsZero() || !rule.WindowEnd.After(rule.WindowStart) || !seam.ValidMoneyCurrency(rule.Currency) || !seam.ValidMoneyAmount(rule.LimitAmount) {
			return nil, "The saved money rule is unqualified."
		}
		if asOf.Before(rule.WindowStart) || !asOf.Before(rule.WindowEnd) {
			continue
		}
		applicable = append(applicable, rule)
	}
	if len(applicable) == 0 {
		return nil, ""
	}
	byCurrency := make(map[string][]seam.MoneyLimitRule)
	for _, rule := range applicable {
		byCurrency[rule.Currency] = append(byCurrency[rule.Currency], rule)
	}
	ceilings := make([]seam.AlertMoneyCeiling, 0, len(applicable))
	for _, rule := range applicable {
		entry := seam.AlertMoneyCeiling{Rule: rule}
		if len(byCurrency[rule.Currency]) != 1 {
			entry.Reason = "More than one estimated-money ceiling applies to this exact lane and currency."
		} else if rule.InactiveReason != "" {
			entry.Reason = "The saved money rule is inactive: " + rule.InactiveReason
		} else if reader == nil {
			entry.Reason = "Estimated-money measurement authority is unavailable."
		} else {
			// The row measures the rule's current period (seam.CeilingPeriodAt).
			query := rule.PeriodQuery(asOf)
			summary, err := reader.MoneyPolicySummary(ctx, query)
			if err != nil {
				entry.Reason = "Estimated-money measurement is unavailable for this rule."
			} else if !validMoneySummaryForQuery(summary, query) {
				entry.Reason = "Estimated-money measurement did not match the saved rule scope, currency, or window."
			} else {
				entry.Summary = &summary
			}
		}
		ceilings = append(ceilings, entry)
	}
	return ceilings, ""
}

func currentMoneyCeiling(ctx context.Context, reader seam.MoneyPolicyReader, rules []seam.MoneyLimitRule, now time.Time) (hit, unknown bool, reason string) {
	type laneCurrency struct {
		scope    seam.RequestLimitScope
		currency string
	}
	byLane := make(map[laneCurrency][]seam.MoneyLimitRule)
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		if rule.WindowStart.IsZero() || rule.WindowEnd.IsZero() || !rule.WindowEnd.After(rule.WindowStart) ||
			!seam.ValidMoneyCurrency(rule.Currency) || !seam.ValidMoneyAmount(rule.LimitAmount) {
			unknown, reason = true, "A current estimated-money rule is unqualified."
			continue
		}
		if now.Before(rule.WindowStart) || !now.Before(rule.WindowEnd) {
			continue
		}
		byLane[laneCurrency{scope: rule.Scope, currency: rule.Currency}] = append(byLane[laneCurrency{scope: rule.Scope, currency: rule.Currency}], rule)
	}
	for _, applicable := range byLane {
		if len(applicable) != 1 {
			unknown, reason = true, "More than one estimated-money ceiling applies to an exact lane and currency."
			continue
		}
		rule := applicable[0]
		if rule.InactiveReason != "" {
			unknown, reason = true, "A current estimated-money rule is inactive."
			continue
		}
		if reader == nil {
			unknown, reason = true, "Estimated-money measurement authority is unavailable."
			continue
		}
		query := rule.PeriodQuery(now)
		summary, err := reader.MoneyPolicySummary(ctx, query)
		if err != nil || !validMoneySummaryForQuery(summary, query) {
			unknown, reason = true, "Current estimated-money ceiling measurement is unavailable."
			continue
		}
		comparison, valid := seam.CompareMoneyAmounts(summary.ValuedSubtotal, rule.LimitAmount)
		if !valid {
			unknown, reason = true, "Current estimated-money ceiling amount is unqualified."
			continue
		}
		if comparison >= 0 {
			hit = true
		} else if !summary.Complete || summary.HasMore {
			unknown, reason = true, "Current estimated-money ceiling coverage is incomplete."
		}
	}
	return hit, unknown, reason
}

// validMoneySummaryForQuery: the summary answers exactly the rule's period query.
func validMoneySummaryForQuery(summary seam.MoneyPolicySummary, query seam.MoneyPolicyQuery) bool {
	if summary.Scope != query.Scope || summary.Currency != query.Currency ||
		!summary.WindowStart.Equal(query.WindowStart) || !summary.WindowEnd.Equal(query.WindowEnd) ||
		!seam.ValidMoneyAmount(summary.ValuedSubtotal) {
		return false
	}
	if summary.Complete {
		if summary.Amount == nil || !seam.ValidMoneyAmount(*summary.Amount) {
			return false
		}
		comparison, valid := seam.CompareMoneyAmounts(*summary.Amount, summary.ValuedSubtotal)
		return valid && comparison == 0
	}
	return summary.Amount == nil
}
