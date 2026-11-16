package usage

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// continuing: the operation is already running (operationAdmitted). A reached
// money limit still holds its next request (reachedCeilingAdmits): money is the
// exception to "in-flight work finishes".
func (s *Store) moneyPolicyDecision(ctx context.Context, a seam.UsageAttribution, auth *seam.PolicyAdmissionAuthorization, observed *moneyAdmissionObservation, continuing bool) (*seam.MoneyPolicyDecision, bool, error) {
	if !s.requirePolicy {
		return nil, false, nil
	}
	base := seam.MoneyPolicyDecision{DecisionID: seam.NewOpaqueID(), AttemptID: a.AttemptID, ConfigRevision: a.ConfigRevision, CreatedAt: a.AdmittedAt.UTC()}
	selections, state, reason, err := s.moneyPolicyRules(ctx, a, auth)
	if err != nil {
		if contextErr := moneyContextError(ctx, err); contextErr != nil {
			return nil, false, contextErr
		}
		base.Outcome, base.Reason = state, reason
		s.logMoneyPolicyDecision(a, &base, err, continuing)
		return &base, false, nil
	}
	observationReason, err := observed.applicable(ctx, s.attempts, selections, auth)
	if err != nil {
		s.log.Info("usage: money admission recapture required", "module", "usage", "operation_id", a.OperationID,
			"attempt_id", a.AttemptID, "reason", observationReason, "provider_dispatch_attempted", false)
		return nil, false, err
	}
	if len(selections) == 0 {
		base.Outcome, base.Reason = state, reason
		s.logMoneyPolicyDecision(a, &base, nil, continuing)
		return &base, false, nil
	}
	var fallback *seam.MoneyPolicyDecision
	for _, selection := range selections {
		d := base
		rule := selection.rule
		d.PolicyID, d.Rule, d.ConfigRevision = rule.PolicyID, &rule, selection.revision
		d.Outcome, d.Reason = "unavailable", selection.reason
		if d.Reason == "" && observationReason != "" {
			d.Reason = observationReason
		}
		if d.Reason == "" {
			query := moneyRuleQuery(rule, a.AdmittedAt)
			summary, ok := observed.summaries[moneyObservationKey(query)]
			comparison, valid := seam.CompareMoneyAmounts(summary.ValuedSubtotal, rule.LimitAmount)
			if !ok || !valid || moneyObservationKey(summary.MoneyPolicyQuery) != moneyObservationKey(query) {
				d.Reason = "money_valuation_unavailable"
			} else {
				d.Summary = &summary
				switch {
				case comparison >= 0 && validSendOnce(auth, ""):
					d.Outcome, d.Reason = "allowed", "operator_send_once"
				case comparison >= 0 && reachedCeilingAdmits(measureMoney, continuing):
					d.Outcome, d.Reason = "allowed", reasonInFlight
				case comparison >= 0:
					d.Outcome, d.Reason = "held", "estimated_lower_bound_reached"
					s.logMoneyPolicyDecision(a, &d, nil, continuing)
					return &d, true, typedPolicy(seam.CodeMoneyLimit, "The estimated-money limit is reached for this connection and period.", "estimated_money_limit_reached")
				case !summary.Complete || summary.HasMore:
					d.Reason = "estimated_money_measurement_incomplete"
				default:
					d.Outcome, d.Reason = "allowed", "estimated_money_below_limit"
				}
			}
		}
		s.logMoneyPolicyDecision(a, &d, err, continuing)
		if fallback == nil || (fallback.Outcome != "unavailable" && d.Outcome == "unavailable") {
			copyDecision := d
			fallback = &copyDecision
		}
	}
	return fallback, false, nil
}

func (s *Store) logMoneyPolicyDecision(a seam.UsageAttribution, d *seam.MoneyPolicyDecision, cause error, continuing bool) {
	var amount, limit, currency any
	var complete, revision any
	var gaps, refs any
	var period, periodStart any
	if d.Rule != nil {
		limit, currency = d.Rule.LimitAmount, d.Rule.Currency
		period, periodStart = d.Rule.Period, moneyRuleQuery(*d.Rule, a.AdmittedAt).WindowStart
	}
	if d.Summary != nil {
		amount, complete, revision = d.Summary.ValuedSubtotal, d.Summary.Complete, d.Summary.Revision
		gaps, refs = len(d.Summary.Gaps), d.Summary.EstimateReferenceCount
	}
	s.log.Info("usage: money policy admission", "module", "usage", "operation_id", a.OperationID, "attempt_id", a.AttemptID,
		"config_revision", d.ConfigRevision, "policy_id", d.PolicyID, "outcome", d.Outcome, "reason", d.Reason,
		"valued_subtotal", amount, "currency", currency, "limit_amount", limit, "period", period, "period_start", periodStart,
		"complete", complete, "usage_revision", revision,
		"gap_count", gaps, "estimate_reference_count", refs, "cause_type", policyCauseType(cause),
		"operation_in_flight", continuing, "vendor_id", a.Metadata.VendorID, "intended_class", a.Metadata.IntendedClass,
		"priced_per_token", seam.PricedPerToken(a.Metadata.VendorID, a.Metadata.IntendedClass), "provider_dispatch_attempted", false)
}
