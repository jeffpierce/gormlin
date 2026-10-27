package conversation

import (
	"context"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CompletePolicyParkRaise attaches the config authority's actual receipt to a
// raise ruling. It never applies configuration itself. The receipt source is
// config.ReadPolicyRulingReceipt, called without a transaction: the config
// group supplies its in-process answer at the join.
func (s *Store) CompletePolicyParkRaise(ctx context.Context, principal, commandID seam.OpaqueID) (seam.PolicyParkRulingReceipt, error) {
	var zero seam.PolicyParkRulingReceipt
	if s == nil || !s.policyParksEnabled || principal == "" || commandID == "" {
		return zero, journalError(seam.CodePolicyUnavailable, "policy_ruling_raise_unavailable", "Policy park ruling completion is unavailable.")
	}
	policyHolds.mu.Lock()
	g, err := rulingLocked(principal, commandID)
	if err != nil {
		policyHolds.mu.Unlock()
		return zero, err
	}
	if g.receipt.Action != seam.PolicyParkRaise || g.command.Raise == nil || g.receipt.ConfigCommandID == "" {
		policyHolds.mu.Unlock()
		return zero, journalError(seam.CodeProtocolUnqualified, "policy_ruling_raise_source_invalid", "The retained ruling is not a valid Raise action.")
	}
	work := policyRulingWork(g)
	policyHolds.mu.Unlock()

	// The config read happens outside the registry lock: it is another group's call.
	actual, override, err := config.ReadPolicyRulingReceipt(ctx, nil, *work.ConfigCommand)
	if err != nil {
		s.log.Warn("conversation.policy_park.raise_receipt_unavailable", "module", "conversation", "command_id", commandID,
			"config_command_id", work.ConfigCommand.CommandID, "error", err)
		return zero, err
	}
	if actual.CommandID != work.ConfigCommand.CommandID || actual.ReceiptID == "" || (actual.Outcome != "applied" && actual.Outcome != "rejected") {
		return zero, policyParkMalformed("policy_ruling_config_receipt_invalid", nil)
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	if g.receipt.ConfigReceipt != nil && g.receipt.ConfigReceipt.ReceiptID != actual.ReceiptID {
		return zero, policyParkMalformed("policy_ruling_config_receipt_conflict", nil)
	}
	if g.receipt.State == "pending" {
		if actual.Outcome == "rejected" {
			if override != nil {
				return zero, policyParkMalformed("rejected_policy_ruling_has_override", nil)
			}
			g.touch("failed", "config_rejected")
		} else {
			if actual.ResultingRevision == nil || override == nil {
				return zero, policyParkMalformed("applied_policy_ruling_source_incomplete", nil)
			}
			hold := policyHolds.holds[g.receipt.ParkID]
			if hold == nil || hold.operation != g.receipt.OperationID || hold.state != "parked" {
				return zero, policyParkMalformed("policy_ruling_active_park_changed", nil)
			}
			if err = retainPolicyRuleOverride(g.receipt.OperationID, commandID, actual, *override); err != nil {
				return zero, err
			}
			hold.touch("ready")
			g.touch("ready", "")
		}
	}
	receipt := actual
	g.receipt.ConfigReceipt = &receipt
	g.receipt.UpdatedAt = time.Now().UTC()
	s.log.Info("conversation.policy_park.raise_completed", "module", "conversation", "command_id", commandID,
		"park_id", g.receipt.ParkID, "operation_id", g.receipt.OperationID, "config_command_id", g.receipt.ConfigCommandID,
		"config_receipt_id", actual.ReceiptID, "config_outcome", actual.Outcome, "ruling_state", g.receipt.State)
	return g.receipt, nil
}

// retainPolicyRuleOverride records the edited rule an applied raise consented
// to. Caller holds policyHolds.mu.
func retainPolicyRuleOverride(operationID, commandID seam.OpaqueID, receipt seam.ConfigApplyReceipt, override seam.PolicyRuleOverride) error {
	if receipt.ResultingRevision == nil || override.ConfigCommandID != receipt.CommandID || override.ConfigRevision.String() != strconv.FormatUint(*receipt.ResultingRevision, 10) {
		return policyParkMalformed("policy_ruling_override_receipt_mismatch", nil)
	}
	override.RulingCommandID = commandID
	if policyOverrideRuleCount(override) != 1 {
		return policyParkMalformed("policy_ruling_override_shape_invalid", nil)
	}
	kind, policyID := "count", ""
	switch {
	case override.CountRule != nil:
		policyID = override.CountRule.PolicyID
	case override.TimeRule != nil:
		kind, policyID = "time", override.TimeRule.PolicyID
	default:
		kind, policyID = "money", override.MoneyRule.PolicyID
	}
	if policyID == "" {
		return policyParkMalformed("policy_ruling_override_identity_invalid", nil)
	}
	kept := policyHolds.overrides[operationID][:0:0]
	for _, o := range policyHolds.overrides[operationID] {
		if k, id := policyOverrideKey(o); k != kind || id != policyID {
			kept = append(kept, o)
		}
	}
	policyHolds.overrides[operationID] = append(kept, override)
	return nil
}

func policyOverrideKey(o seam.PolicyRuleOverride) (string, string) {
	switch {
	case o.CountRule != nil:
		return "count", o.CountRule.PolicyID
	case o.TimeRule != nil:
		return "time", o.TimeRule.PolicyID
	case o.MoneyRule != nil:
		return "money", o.MoneyRule.PolicyID
	}
	return "", ""
}

func policyOverrideRuleCount(override seam.PolicyRuleOverride) int {
	count := 0
	for _, present := range []bool{override.CountRule != nil, override.TimeRule != nil, override.MoneyRule != nil} {
		if present {
			count++
		}
	}
	return count
}
