package usage

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	timePolicyAllowed       = "allowed"
	timePolicyHeld          = "held"
	timePolicyUnavailable   = "unavailable"
	timePolicyDisabled      = "disabled"
	timePolicyOutsideWindow = "outside_window"
	timePolicyNotConfigured = "not_configured"
)

// A reached limit holds the request unless the request's lane only warns
// (seam.TimeLimitWarnsOnly of the request's class) or the operation is
// already running (continuing, reachedCeilingAdmits).
func (s *Store) timePolicyDecisionWithAuthorization(ctx context.Context, a seam.UsageAttribution, auth *seam.PolicyAdmissionAuthorization, continuing bool) (*seam.TimePolicyDecision, bool, error) {
	if !s.requirePolicy {
		return nil, false, nil
	}
	d := &seam.TimePolicyDecision{
		DecisionID: seam.NewOpaqueID(), AttemptID: a.AttemptID, ConfigRevision: a.ConfigRevision,
		Outcome: timePolicyUnavailable, CreatedAt: a.AdmittedAt.UTC(),
	}
	markUnavailable := func(reason string, cause error) (*seam.TimePolicyDecision, bool, error) {
		d.Outcome, d.Reason = timePolicyUnavailable, reason
		s.logTimePolicyDecision(a, d, cause)
		return d, false, nil
	}
	revision, err := revisionNumber(a.ConfigRevision)
	if err != nil {
		return markUnavailable("policy_revision_missing", err)
	}
	snapshot, err := s.policyConfigAt(ctx, revision)
	if err != nil {
		if ctx.Err() != nil {
			return d, false, ctx.Err()
		}
		return markUnavailable("policy_snapshot_unavailable", err)
	}
	if err := s.validatePolicyAttemptSelection(ctx, snapshot.Config, a, auth); err != nil {
		return markUnavailable("binding_scope_unqualified", err)
	}

	_, timeRules, _, overrideRevisions, authorizationReason := overlayPolicyAuthorization(a, snapshot.Config.RequestLimits, snapshot.Config.TimeLimits, snapshot.Config.MoneyLimits, auth)
	now := a.AdmittedAt.UTC()
	var firstEnabled, firstDisabled, inapplicable *seam.TimeLimitRule
	var selected *seam.TimeLimitRule
	matched, disabled, enabled, inactive, invalid := false, false, false, false, false
	for i := range timeRules {
		rule := timeRules[i]
		if !sameScope(a, rule.Scope) {
			continue
		}
		matched = true
		if !rule.Enabled {
			disabled = true
			if firstDisabled == nil {
				copyRule := rule
				firstDisabled = &copyRule
			}
			continue
		}
		enabled = true
		if firstEnabled == nil {
			copyRule := rule
			firstEnabled = &copyRule
		}
		// Disabled rules and enabled rules with a valid window that does not
		// cover this admission cannot make the current applicable rule unestablished.
		// Malformed windows leave the rule unestablished because their applicability cannot
		// be established from the accepted snapshot.
		if !rule.WindowStart.Before(rule.WindowEnd) {
			invalid = true
			if inapplicable == nil {
				copyRule := rule
				inapplicable = &copyRule
			}
			continue
		}
		if now.Before(rule.WindowStart) || !now.Before(rule.WindowEnd) {
			continue
		}
		if rule.InactiveReason != "" {
			inactive = true
			if inapplicable == nil {
				copyRule := rule
				inapplicable = &copyRule
			}
			continue
		}
		if rule.PolicyID == "" || rule.LimitMilliseconds < 0 {
			invalid = true
			if inapplicable == nil {
				copyRule := rule
				inapplicable = &copyRule
			}
			continue
		}
		if selected != nil {
			invalid = true
			if inapplicable == nil {
				copyRule := rule
				inapplicable = &copyRule
			}
			continue
		}
		copyRule := rule
		selected = &copyRule
	}
	if inactive || invalid {
		d.Reason = "inactive_or_invalid_exact_rule"
		if inapplicable != nil {
			d.Rule, d.PolicyID = cloneTimeLimitRule(inapplicable), inapplicable.PolicyID
			d.ConfigRevision = authorizedRuleRevision(overrideRevisions, true, inapplicable.PolicyID, a.ConfigRevision)
		}
		return markUnavailable(d.Reason, nil)
	}
	if selected == nil {
		if authorizationReason != "" {
			return markUnavailable(authorizationReason, nil)
		}
		switch {
		case enabled:
			d.Outcome, d.Reason = timePolicyOutsideWindow, "no_enabled_rule_covers_admission_time"
			selected = firstEnabled
		case disabled:
			d.Outcome, d.Reason = timePolicyDisabled, "all_exact_rules_disabled"
			selected = firstDisabled
		case !matched:
			d.Outcome, d.Reason = timePolicyNotConfigured, "no_exact_time_rule"
		}
		if selected != nil {
			d.Rule, d.PolicyID = cloneTimeLimitRule(selected), selected.PolicyID
			d.ConfigRevision = authorizedRuleRevision(overrideRevisions, true, selected.PolicyID, a.ConfigRevision)
		}
		s.logTimePolicyDecision(a, d, nil)
		return d, false, nil
	}
	d.PolicyID, d.Rule = selected.PolicyID, cloneTimeLimitRule(selected)
	d.ConfigRevision = authorizedRuleRevision(overrideRevisions, true, selected.PolicyID, a.ConfigRevision)
	// A recurring rule measures only its current period (seam.CeilingPeriodAt).
	q := selected.PeriodQuery(now)
	if err := validTimePolicyQuery(q); err != nil {
		return markUnavailable("invalid_exact_rule_window_or_scope", nil)
	}
	summary, err := s.timePolicySummary(ctx, q, now)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			if ctx.Err() != nil {
				return d, false, ctx.Err()
			}
			return d, false, err
		}
		return markUnavailable("elapsed_measurement_unavailable", err)
	}
	d.Summary = &summary
	if summary.ElapsedMilliseconds >= selected.LimitMilliseconds {
		if validSendOnce(auth, authorizationReason) {
			d.Outcome, d.Reason = timePolicyAllowed, "operator_send_once"
			s.logTimePolicyDecision(a, d, nil)
			return d, false, nil
		}
		// The request's own class decides: the rule's saved class can be the
		// other one of its lane (seam.SameLaneClass).
		if seam.TimeLimitWarnsOnly(policyScope(a)) {
			d.Outcome, d.Reason = timePolicyAllowed, "elapsed_limit_reached_warn_only"
			s.logTimePolicyDecision(a, d, nil)
			s.log.Warn("usage: elapsed-time ceiling reached; this lane only warns, so work goes on", "module", "usage",
				"operation_id", a.OperationID, "attempt_id", a.AttemptID, "policy_id", d.PolicyID,
				"limit_milliseconds", selected.LimitMilliseconds, "elapsed_milliseconds", summary.ElapsedMilliseconds,
				"account_id", selected.Scope.AccountID, "route_instance_id", selected.Scope.RouteInstanceID,
				"vendor_model_id", selected.Scope.VendorModelID, "intended_class", a.Metadata.IntendedClass,
				"rule_intended_class", selected.Scope.IntendedClass)
			return d, false, nil
		}
		if reachedCeilingAdmits(measureElapsed, continuing) && authorizationReason == "" {
			d.Outcome, d.Reason = timePolicyAllowed, reasonInFlight
			s.logTimePolicyDecision(a, d, nil)
			return d, false, nil
		}
		d.Outcome, d.Reason = timePolicyHeld, "elapsed_lower_bound_reached"
		s.logTimePolicyDecision(a, d, nil)
		return d, true, typedPolicy(seam.CodeTimeLimit, "The elapsed-time limit is reached for this connection and period.", "elapsed_limit_reached")
	}
	if !summary.Complete || summary.HasMore {
		d.Outcome, d.Reason = timePolicyUnavailable, "elapsed_measurement_incomplete"
		s.logTimePolicyDecision(a, d, nil)
		return d, false, nil
	}
	if authorizationReason != "" {
		d.Outcome, d.Reason = timePolicyUnavailable, authorizationReason
		s.logTimePolicyDecision(a, d, nil)
		return d, false, nil
	}
	d.Outcome, d.Reason = timePolicyAllowed, "elapsed_time_below_limit"
	s.logTimePolicyDecision(a, d, nil)
	return d, false, nil
}

func cloneTimeLimitRule(rule *seam.TimeLimitRule) *seam.TimeLimitRule {
	if rule == nil {
		return nil
	}
	copyRule := *rule
	return &copyRule
}

func (s *Store) logTimePolicyDecision(a seam.UsageAttribution, d *seam.TimePolicyDecision, cause error) {
	scope := policyScope(a)
	if d.Rule != nil {
		scope = d.Rule.Scope
	}
	var elapsed any
	var complete, more any
	var gaps, intervals any
	var period, periodStart, periodEnd any
	if d.Rule != nil {
		period = d.Rule.Period
	}
	if d.Summary != nil {
		elapsed, complete, more = d.Summary.ElapsedMilliseconds, d.Summary.Complete, d.Summary.HasMore
		gaps, intervals = len(d.Summary.Gaps), d.Summary.QualifiedIntervals
		periodStart, periodEnd = d.Summary.WindowStart, d.Summary.WindowEnd
	}
	s.log.Info("usage: time policy admission", "module", "usage", "operation_id", a.OperationID,
		"attempt_id", a.AttemptID, "config_revision", a.ConfigRevision, "policy_id", d.PolicyID,
		"outcome", d.Outcome, "reason", d.Reason, "limit_milliseconds", limitMilliseconds(d.Rule),
		"elapsed_milliseconds", elapsed, "complete", complete, "has_more", more,
		"period", period, "period_start", periodStart, "period_end", periodEnd,
		"qualified_intervals", intervals, "gap_count", gaps, "cause_type", policyCauseType(cause),
		"account_id", scope.AccountID, "route_instance_id", scope.RouteInstanceID,
		"vendor_model_id", scope.VendorModelID, "execution_mode", scope.ExecutionMode,
		"model_binding_id", scope.ModelBindingID, "billing_lane_id", scope.BillingLaneID,
		"intended_class", a.Metadata.IntendedClass, "rule_intended_class", scope.IntendedClass)
}

func limitMilliseconds(rule *seam.TimeLimitRule) any {
	if rule == nil {
		return nil
	}
	return rule.LimitMilliseconds
}
