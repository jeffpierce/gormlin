package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CompletePolicyParkRaise records what a Raise ruling's settings edit actually
// did. The controller applies the edit through the config authority and hands
// over that call's result in-process; this never applies configuration itself.
// Applied: every raised rule is read back from the live configuration and
// kept as an override before the held turn becomes ready to resume.
// Rejected or failed: the ruling fails carrying that cause, which is returned,
// and the turn stays parked for another ruling. A Cancel or Stop that already
// moved the ruling off pending wins; the edit's result is only attached to it.
func (s *Store) CompletePolicyParkRaise(_ context.Context, commandID seam.OpaqueID, applied seam.ConfigApplyReceipt, applyErr error) (seam.PolicyParkRulingReceipt, error) {
	policyHolds.mu.Lock()
	g, err := rulingLocked(commandID)
	if err != nil {
		policyHolds.mu.Unlock()
		return seam.PolicyParkRulingReceipt{}, err
	}
	patch, wasPending := *g.command.Raise, g.receipt.State == "pending"
	policyHolds.mu.Unlock()

	cause, failure := "", applyErr
	if failure != nil {
		cause = "config_apply_failed"
	} else if applied.Outcome != "applied" {
		cause, failure = "config_rejected", journalError(applied.ErrorCode, "policy_ruling_config_rejected", applied.Message)
	}
	// The live settings read happens outside the registry lock: it is the
	// config authority's call. A ruling Cancel or Stop already moved needs none.
	var overrides []seam.PolicyRuleOverride
	var revision seam.ConfigRevision
	if failure == nil && wasPending {
		if s.standingAuthority == nil {
			failure = journalError(seam.CodePolicyUnavailable, "policy_park_settings_unavailable", "The configuration authority is not connected.")
		} else {
			overrides, failure = s.standingAuthority.RaisedPolicyRules(patch)
		}
		if failure != nil {
			cause = "raised_rule_unavailable"
		}
	}

	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	if applyErr == nil {
		receipt := applied
		g.receipt.ConfigReceipt = &receipt
	}
	resumed := false
	if g.receipt.State == "pending" {
		if failure != nil {
			g.touch("failed", cause)
		} else {
			for _, override := range overrides {
				override.RulingCommandID, override.ConfigCommandID = commandID, g.receipt.ConfigCommandID
				revision = override.ConfigRevision
				retainPolicyRuleOverride(g.receipt.OperationID, override)
			}
			policyHolds.holds[g.receipt.ParkID].touch("ready")
			g.touch("ready", "")
			resumed = true
		}
	} else {
		g.receipt.UpdatedAt = time.Now().UTC()
	}
	log := s.log.Info
	if failure != nil {
		log = s.log.Warn
	}
	log("conversation.policy_park.raise_completed", "module", "conversation", "receipt", true, "command_id", commandID,
		"park_id", g.receipt.ParkID, "operation_id", g.receipt.OperationID, "config_command_id", g.receipt.ConfigCommandID,
		"config_outcome", applied.Outcome, "config_revision", revision,
		"ruling_state", g.receipt.State, "park_ready", resumed, "cause", cause, "error", failure)
	return g.receipt, failure
}

// retainPolicyRuleOverride records the edited rule an applied raise consented
// to, replacing an earlier raise of the same rule. Caller holds policyHolds.mu.
func retainPolicyRuleOverride(operationID seam.OpaqueID, override seam.PolicyRuleOverride) {
	kind, policyID := policyOverrideKey(override)
	kept := policyHolds.overrides[operationID][:0:0]
	for _, o := range policyHolds.overrides[operationID] {
		if k, id := policyOverrideKey(o); k != kind || id != policyID {
			kept = append(kept, o)
		}
	}
	policyHolds.overrides[operationID] = append(kept, override)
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
