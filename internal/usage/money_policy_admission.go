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
		s.logMoneyPolicyDecision(a, &base, err, continuing, moneyPriceProbe{})
		return &base, false, nil
	}
	observationReason, err := observed.applicable(ctx, s.attempts, selections, auth)
	if err != nil {
		s.log.Info("usage: money admission recapture required", "module", "usage", "operation_id", a.OperationID,
			"attempt_id", a.AttemptID, "reason", observationReason, "provider_dispatch_attempted", false)
		return nil, false, err
	}
	price := observed.priceProbe()
	if len(selections) == 0 {
		base.Outcome, base.Reason = state, reason
		s.logMoneyPolicyDecision(a, &base, nil, continuing, price)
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
			measured := ok && valid && moneyObservationKey(summary.MoneyPolicyQuery) == moneyObservationKey(query)
			if measured {
				d.Summary = &summary
			}
			sendOnce := validSendOnce(auth, "")
			s.noteMoneyPrice(a, price, !sendOnce)
			switch {
			// A model with no price cannot be measured: it is held like a
			// reached ceiling, running work included, unless sent once.
			case price.unpriced() && sendOnce:
				d.Outcome, d.Reason = "allowed", "operator_send_once"
			case price.unpriced():
				d.Outcome, d.Reason = "held", reasonModelPriceUnavailable
				s.logMoneyPolicyDecision(a, &d, nil, continuing, price)
				return &d, true, typedPolicy(seam.CodeMoneyLimit, price.holdMessage(requestModel(a)), reasonModelPriceUnavailable)
			case !measured:
				d.Reason = "money_valuation_unavailable"
			case comparison >= 0 && sendOnce:
				d.Outcome, d.Reason = "allowed", "operator_send_once"
			case comparison >= 0 && reachedCeilingAdmits(measureMoney, continuing):
				d.Outcome, d.Reason = "allowed", reasonInFlight
			case comparison >= 0:
				d.Outcome, d.Reason = "held", "estimated_lower_bound_reached"
				s.logMoneyPolicyDecision(a, &d, nil, continuing, price)
				return &d, true, typedPolicy(seam.CodeMoneyLimit, "The estimated-money limit is reached for this connection and period.", "estimated_money_limit_reached")
			case !summary.Complete || summary.HasMore:
				d.Reason = "estimated_money_measurement_incomplete"
			default:
				d.Outcome, d.Reason = "allowed", "estimated_money_below_limit"
			}
		}
		s.logMoneyPolicyDecision(a, &d, err, continuing, price)
		if fallback == nil || (fallback.Outcome != "unavailable" && d.Outcome == "unavailable") {
			copyDecision := d
			fallback = &copyDecision
		}
	}
	return fallback, false, nil
}

// price is the request's own price probe; its state is "not_asked" when no
// money rule measures the lane.
func (s *Store) logMoneyPolicyDecision(a seam.UsageAttribution, d *seam.MoneyPolicyDecision, cause error, continuing bool, price moneyPriceProbe) {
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
		"priced_per_token", seam.PricedPerToken(a.Metadata.VendorID, a.Metadata.IntendedClass),
		"vendor_model_id", requestModel(a), "model_price", price.state(), "price_cause", price.cause,
		"price_source", price.source, "pricing_snapshot_id", price.snapshot, "provider_dispatch_attempted", false)
}
