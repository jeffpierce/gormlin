package config

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PolicyRulingReceiptReader is the read-only transaction surface needed to
// qualify a ruling's durable config command and resulting immutable snapshot.
type PolicyRulingReceiptReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

// ReadPolicyRulingReceipt proves that command is the actual retained config
// action, then returns only its selected normalized rule from the exact applied
// snapshot. It performs no write, activation, publication, or runtime delivery.
func ReadPolicyRulingReceipt(ctx context.Context, q PolicyRulingReceiptReader, command seam.ConfigApplyCommand) (seam.ConfigApplyReceipt, *seam.PolicyRuleOverride, error) {
	if q == nil {
		return seam.ConfigApplyReceipt{}, nil, errors.New("policy ruling config receipt reader is unavailable")
	}
	var exists int
	if err := q.QueryRow(ctx, `SELECT 1 FROM configuration_actions WHERE command_id=?`, string(command.CommandID)).Scan(&exists); err != nil {
		return seam.ConfigApplyReceipt{}, nil, err
	}
	if !boundedCommandID(command.CommandID) || command.Source != "policy_park_ruling" || validateEndpoint(command.Endpoint) != nil {
		return seam.ConfigApplyReceipt{}, nil, configError(seam.CodeConfigInvalid, "policy_ruling_config_command", "The retained ceiling ruling does not name a qualified configuration command.")
	}
	countRule, timeRule, moneyRule := command.Patch.RequestLimit, command.Patch.TimeLimit, command.Patch.MoneyLimit
	if configPatchCount(command.Patch) != 1 || !(countRule != nil && timeRule == nil && moneyRule == nil || countRule == nil && timeRule != nil && moneyRule == nil || countRule == nil && timeRule == nil && moneyRule != nil) || command.FileInput != nil {
		return seam.ConfigApplyReceipt{}, nil, configError(seam.CodeConfigInvalid, "policy_ruling_config_patch", "A ceiling ruling must retain exactly one typed request-count, elapsed-time or money rule patch.")
	}

	prepared, err := (&Authority{}).prepareControl(ctx, q, cloneControlCommand(command))
	if err != nil {
		return seam.ConfigApplyReceipt{}, nil, err
	}
	if prepared == nil || !prepared.Replayed() {
		return seam.ConfigApplyReceipt{}, nil, configError(seam.CodePolicyUnavailable, "policy_ruling_config_action_missing", "The retained ceiling ruling has no durable matching configuration receipt.")
	}
	receipt := prepared.Receipt()
	if receipt.CommandID != command.CommandID || receipt.ReceiptID == "" {
		return receipt, nil, configError(seam.CodePolicyUnavailable, "policy_ruling_config_receipt_identity", "The retained configuration receipt identity is incomplete.")
	}
	if receipt.Outcome == "rejected" {
		return receipt, nil, nil
	}
	if receipt.Outcome != "applied" || receipt.ResultingRevision == nil || *receipt.ResultingRevision == 0 || *receipt.ResultingRevision > uint64(1<<63-1) {
		return receipt, nil, configError(seam.CodePolicyUnavailable, "policy_ruling_config_receipt_outcome", "The retained configuration receipt has no valid applied revision.")
	}

	snapshot, err := readRevision(ctx, q, *receipt.ResultingRevision)
	if err != nil {
		return receipt, nil, err
	}
	override := &seam.PolicyRuleOverride{ConfigCommandID: command.CommandID, ConfigRevision: seam.ConfigRevisionInt(int64(*receipt.ResultingRevision))}
	if countRule != nil {
		expected, ok, err := normalizedRequestRulingRule(snapshot.Config, *countRule)
		if err != nil {
			return receipt, nil, configError(seam.CodePolicyUnavailable, "policy_ruling_config_patch_mismatch", "The retained request-count patch cannot be normalized against its resulting snapshot.")
		}
		actual, actualOK := uniqueRequestRule(snapshot.Config.RequestLimits, countRule.PolicyID)
		if !ok || !actualOK || !sameRequestRule(*expected, *actual) {
			return receipt, nil, configError(seam.CodePolicyUnavailable, "policy_ruling_count_rule_unqualified", "The applied receipt does not contain the exact normalized request-count rule that was authored.")
		}
		override.CountRule = actual
	} else if timeRule != nil {
		expected, ok, err := normalizedTimeRulingRule(snapshot.Config, *timeRule)
		if err != nil {
			return receipt, nil, configError(seam.CodePolicyUnavailable, "policy_ruling_config_patch_mismatch", "The retained elapsed-time patch cannot be normalized against its resulting snapshot.")
		}
		actual, actualOK := uniqueTimeRule(snapshot.Config.TimeLimits, timeRule.PolicyID)
		if !ok || !actualOK || !sameTimeRule(*expected, *actual) {
			return receipt, nil, configError(seam.CodePolicyUnavailable, "policy_ruling_time_rule_unqualified", "The applied receipt does not contain the exact normalized elapsed-time rule that was authored.")
		}
		override.TimeRule = actual
	} else {
		expected, ok, err := normalizedMoneyRulingRule(snapshot.Config, *moneyRule)
		if err != nil {
			return receipt, nil, configError(seam.CodePolicyUnavailable, "policy_ruling_config_patch_mismatch", "The retained money patch cannot be normalized against its resulting snapshot.")
		}
		actual, actualOK := uniqueMoneyRule(snapshot.Config.MoneyLimits, moneyRule.PolicyID)
		if !ok || !actualOK || !sameMoneyRule(*expected, *actual) {
			return receipt, nil, configError(seam.CodePolicyUnavailable, "policy_ruling_money_rule_unqualified", "The applied receipt does not contain the exact normalized money rule that was authored.")
		}
		override.MoneyRule = actual
	}
	return receipt, override, nil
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
