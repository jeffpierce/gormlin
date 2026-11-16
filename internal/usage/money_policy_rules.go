package usage

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type moneyRuleSelection struct {
	rule     seam.MoneyLimitRule
	revision seam.ConfigRevision
	reason   string
}

func (s *Store) moneyPolicyRules(ctx context.Context, a seam.UsageAttribution, auth *seam.PolicyAdmissionAuthorization) ([]moneyRuleSelection, string, string, error) {
	revision, err := revisionNumber(a.ConfigRevision)
	if err != nil {
		return nil, "unavailable", "policy_revision_missing", err
	}
	snapshot, err := s.policyConfigAt(ctx, revision)
	if err != nil {
		return nil, "unavailable", "policy_snapshot_unavailable", err
	}
	if err := s.validatePolicyAttemptSelection(ctx, snapshot.Config, a, auth); err != nil {
		return nil, "unavailable", "binding_scope_unqualified", err
	}
	_, _, rules, revisions, authReason := overlayPolicyAuthorization(a, snapshot.Config.RequestLimits, snapshot.Config.TimeLimits, snapshot.Config.MoneyLimits, auth)
	if authReason != "" {
		return nil, "unavailable", authReason, nil
	}
	var selected []moneyRuleSelection
	matched, enabled := false, false
	now := a.AdmittedAt.UTC()
	for _, rule := range rules {
		if !sameScope(a, rule.Scope) {
			continue
		}
		matched = true
		if !rule.Enabled {
			continue
		}
		enabled = true
		slot := moneyRuleSelection{rule: rule, revision: a.ConfigRevision}
		if r, ok := revisions[policyRuleKey{money: true, policyID: rule.PolicyID}]; ok {
			slot.revision = r
		}
		if rule.WindowStart.IsZero() || rule.WindowEnd.IsZero() || !rule.WindowStart.Before(rule.WindowEnd) {
			slot.reason = "invalid_exact_rule_window"
		} else if now.Before(rule.WindowStart) || !now.Before(rule.WindowEnd) {
			continue
		}
		if slot.reason == "" && (rule.PolicyID == "" || !seam.ValidMoneyAmount(rule.LimitAmount) || !seam.ValidMoneyCurrency(rule.Currency)) {
			slot.reason = "invalid_exact_money_rule"
		}
		if slot.reason == "" && rule.InactiveReason != "" {
			slot.reason = "inactive_exact_rule"
		}
		// Only a lane priced per token has spend to measure (seam.PricedPerToken).
		if !seam.PricedPerToken(a.Metadata.VendorID, a.Metadata.IntendedClass) {
			slot.reason = "not_metered_api"
		}
		selected = append(selected, slot)
	}
	for i := range selected {
		for j := i + 1; j < len(selected); j++ {
			if selected[i].rule.Currency == selected[j].rule.Currency {
				selected[i].reason, selected[j].reason = "ambiguous_exact_currency_rule", "ambiguous_exact_currency_rule"
			}
		}
	}
	if len(selected) > 0 {
		return selected, "", "", nil
	}
	if !matched {
		return nil, "not_configured", "no_exact_money_rule", nil
	}
	if enabled {
		return nil, "outside_window", "no_enabled_rule_covers_admission_time", nil
	}
	return nil, "disabled", "all_exact_money_rules_disabled", nil
}

// moneyRuleQuery is what a money rule measures for one admission: the period
// containing the attempt's admission time, so the preflight capture and the
// decision under the writer lock name the same window.
func moneyRuleQuery(rule seam.MoneyLimitRule, admittedAt time.Time) seam.MoneyPolicyQuery {
	return rule.PeriodQuery(admittedAt)
}

func moneyContextError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
