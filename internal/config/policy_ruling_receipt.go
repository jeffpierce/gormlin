package config

import (
	"context"
	"database/sql"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PolicyRulingReceiptReader is kept for the ReadPolicyRulingReceipt signature.
type PolicyRulingReceiptReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

// ReadPolicyRulingReceipt used to prove that a ruling's config command was the
// actual retained config action. Config actions are no longer retained
// (receipts are deleted), so there is nothing to prove it against: it fails at
// the point of cause. The caller (policy ruling) must stop requiring a retained
// config receipt; see join_needs_config.go.
func ReadPolicyRulingReceipt(_ context.Context, _ PolicyRulingReceiptReader, command seam.ConfigApplyCommand) (seam.ConfigApplyReceipt, *seam.PolicyRuleOverride, error) {
	slog.Warn("policy ruling config receipt requested but receipts are not retained", "module", "config",
		"command_id", command.CommandID, "cause", "config_receipts_deleted")
	return seam.ConfigApplyReceipt{}, nil, errPolicyRulingReceiptsDeleted()
}

func normalizedRequestRulingRule(base Config, authored seam.RequestLimitRule) (*seam.RequestLimitRule, bool, error) {
	if err := validateAuthoredRequestLimit(base, authored); err != nil {
		return nil, false, err
	}
	candidate := cloneConfig(base)
	rule := authored
	rule.InactiveReason = ""
	found := false
	for i := range candidate.RequestLimits {
		if candidate.RequestLimits[i].PolicyID == rule.PolicyID {
			candidate.RequestLimits[i], found = rule, true
			break
		}
	}
	if !found {
		candidate.RequestLimits = append(candidate.RequestLimits, rule)
	}
	normalized, _ := normalizeRequestLimits(candidate)
	matched, ok := uniqueRequestRule(normalized, rule.PolicyID)
	return matched, ok, nil
}

func normalizedTimeRulingRule(base Config, authored seam.TimeLimitRule) (*seam.TimeLimitRule, bool, error) {
	if err := validateAuthoredTimeLimit(base, authored); err != nil {
		return nil, false, err
	}
	candidate := cloneConfig(base)
	rule := authored
	rule.InactiveReason = ""
	found := false
	for i := range candidate.TimeLimits {
		if candidate.TimeLimits[i].PolicyID == rule.PolicyID {
			candidate.TimeLimits[i], found = rule, true
			break
		}
	}
	if !found {
		candidate.TimeLimits = append(candidate.TimeLimits, rule)
	}
	normalized, _ := normalizeTimeLimits(candidate)
	matched, ok := uniqueTimeRule(normalized, rule.PolicyID)
	return matched, ok, nil
}

func uniqueRequestRule(rules []seam.RequestLimitRule, policyID string) (*seam.RequestLimitRule, bool) {
	var match *seam.RequestLimitRule
	for i := range rules {
		if rules[i].PolicyID == policyID {
			if match != nil {
				return nil, false
			}
			copyRule := rules[i]
			match = &copyRule
		}
	}
	return match, match != nil
}

func uniqueTimeRule(rules []seam.TimeLimitRule, policyID string) (*seam.TimeLimitRule, bool) {
	var match *seam.TimeLimitRule
	for i := range rules {
		if rules[i].PolicyID == policyID {
			if match != nil {
				return nil, false
			}
			copyRule := rules[i]
			match = &copyRule
		}
	}
	return match, match != nil
}

func sameRequestRule(a, b seam.RequestLimitRule) bool {
	return a.PolicyID == b.PolicyID && a.Scope == b.Scope && a.Enabled == b.Enabled &&
		a.RequestLimit == b.RequestLimit && a.WindowStart.Equal(b.WindowStart) &&
		a.WindowEnd.Equal(b.WindowEnd) && a.InactiveReason == b.InactiveReason
}

func sameTimeRule(a, b seam.TimeLimitRule) bool {
	return a.PolicyID == b.PolicyID && a.Scope == b.Scope && a.Enabled == b.Enabled &&
		a.LimitMilliseconds == b.LimitMilliseconds && a.WindowStart.Equal(b.WindowStart) &&
		a.WindowEnd.Equal(b.WindowEnd) && a.InactiveReason == b.InactiveReason
}
