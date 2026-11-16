package alerts

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// currentCeilingBadge combines established request-count, elapsed-time, and
// usage-owned estimated-money ceilings. Provider-billed costs are separate.
func (a *Authority) currentCeilingBadge(ctx context.Context, view seam.ConfigView, preferences []seam.AlertPreference, badge seam.AlertBadgeObservation) seam.AlertBadgeObservation {
	if !badge.Observed {
		return badge
	}
	if !preferenceEnabled(preferences, seam.AlertCeilingReached, seam.AlertBadge) {
		badge.CeilingStopped = false
		if badge.Reason == "" {
			badge.Reason = "The badge preference excludes current ceiling stops."
		}
		return badge
	}

	now := time.Now().UTC()
	hit, unknown, reason := a.currentRequestCeiling(ctx, view.Rules, now)
	timeHit, timeUnknown, timeReason := currentTimeCeiling(ctx, a.log, a.policy, view.TimeRules, now)
	moneyHit, moneyUnknown, moneyReason := currentMoneyCeiling(ctx, a.money, view.MoneyRules, now)
	hit = hit || timeHit || moneyHit
	unknown = unknown || timeUnknown || moneyUnknown
	if reason == "" {
		reason = timeReason
	}
	if reason == "" {
		reason = moneyReason
	}
	badge.CeilingStopped = hit
	// A proven hit is sufficient for the aggregate OR even if another lane is
	// unavailable. Unobserved matters only when no lane established a hit.
	if !hit && unknown {
		badge.Observed = false
		if reason == "" {
			reason = "Current request-count, elapsed-time or estimated-money ceiling state is unavailable."
		}
		badge.Reason = reason
	}
	return badge
}

func (a *Authority) currentRequestCeiling(ctx context.Context, rules []seam.RequestLimitRule, now time.Time) (hit, unknown bool, reason string) {
	byScope := make(map[seam.RequestLimitScope][]seam.RequestLimitRule)
	for _, rule := range rules {
		if !rule.Enabled || rule.InactiveReason != "" || now.Before(rule.WindowStart) || !now.Before(rule.WindowEnd) {
			continue
		}
		byScope[rule.Scope] = append(byScope[rule.Scope], rule)
	}
	for scope, applicable := range byScope {
		if len(applicable) != 1 {
			unknown = true
			reason = "More than one request-count ceiling applies to an exact lane."
			continue
		}
		rule := applicable[0]
		if rule.RequestLimit < 0 {
			unknown = true
			reason = "A current request-count ceiling has an invalid limit."
			continue
		}
		if a.policy == nil {
			unknown = true
			reason = "Current request-count ceiling state is unavailable."
			continue
		}
		summary, err := a.policy.PolicySummary(ctx, seam.RequestPolicyQuery{Scope: scope, WindowStart: rule.WindowStart, WindowEnd: rule.WindowEnd})
		if err != nil || !sameScope(summary.Scope, scope) || !summary.WindowStart.Equal(rule.WindowStart) || !summary.WindowEnd.Equal(rule.WindowEnd) || summary.Occupied < 0 {
			unknown = true
			reason = "Current request-count ceiling state is unavailable."
			continue
		}
		if summary.Completeness != "complete" {
			unknown = true
			reason = "Current request-count ceiling coverage is incomplete."
		} else if summary.Occupied >= rule.RequestLimit {
			hit = true
		}
	}
	return hit, unknown, reason
}
