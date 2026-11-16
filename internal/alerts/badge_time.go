package alerts

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// currentTimeCeiling treats elapsed summaries as lower bounds. A reached
// lower bound is definitive even when the rest of the scan has gaps.
func currentTimeCeiling(ctx context.Context, log *slog.Logger, policy seam.RequestPolicyReader, rules []seam.TimeLimitRule, now time.Time) (hit, unknown bool, reason string) {
	byScope := make(map[seam.RequestLimitScope][]seam.TimeLimitRule)
	for _, rule := range rules {
		if !rule.Enabled || rule.InactiveReason != "" {
			continue
		}
		if rule.WindowStart.IsZero() || rule.WindowEnd.IsZero() || !rule.WindowEnd.After(rule.WindowStart) {
			unknown = true
			reason = "A current elapsed-time rule has an unqualified window."
			continue
		}
		if now.Before(rule.WindowStart) || !now.Before(rule.WindowEnd) {
			continue
		}
		byScope[rule.Scope] = append(byScope[rule.Scope], rule)
	}
	for scope, applicable := range byScope {
		if len(applicable) != 1 {
			unknown = true
			reason = "More than one elapsed-time ceiling applies to an exact lane."
			continue
		}
		rule := applicable[0]
		if rule.LimitMilliseconds < 0 {
			unknown = true
			reason = "A current elapsed-time ceiling has an invalid limit."
			continue
		}
		reader, ok := policy.(seam.TimePolicyReader)
		if !ok || reader == nil {
			unknown = true
			reason = "Elapsed-time measurement authority is unavailable."
			continue
		}
		summary, err := reader.TimePolicySummary(ctx, seam.TimePolicyQuery{Scope: scope, WindowStart: rule.WindowStart, WindowEnd: rule.WindowEnd})
		if err != nil || !sameScope(summary.Scope, scope) || !summary.WindowStart.Equal(rule.WindowStart) || !summary.WindowEnd.Equal(rule.WindowEnd) || summary.ElapsedMilliseconds < 0 {
			unknown = true
			reason = "Current elapsed-time ceiling measurement is unavailable."
			continue
		}
		// A warn-only lane past its limit keeps dispatching, so it is no stop
		// and the badge does not say dispatch has halted.
		if summary.ElapsedMilliseconds >= rule.LimitMilliseconds && summary.WarnOnly {
			if log != nil {
				log.Debug("alerts time ceiling reached on a warn-only lane", "module", "alerts", "policy_id", rule.PolicyID,
					"billing_lane_id", scope.BillingLaneID, "decision", "not_a_ceiling_stop", "cause", "lane warns only")
			}
		} else if summary.ElapsedMilliseconds >= rule.LimitMilliseconds {
			hit = true
		} else if !summary.Complete || summary.HasMore {
			unknown = true
			reason = "Current elapsed-time ceiling coverage is incomplete."
		}
	}
	return hit, unknown, reason
}
