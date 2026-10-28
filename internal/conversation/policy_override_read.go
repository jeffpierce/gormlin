package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// policyOverridesLocked returns the edited rules this operation's rulings
// consented to. Caller holds policyHolds.mu.
func policyOverridesLocked(operationID seam.OpaqueID) []seam.PolicyRuleOverride {
	return append([]seam.PolicyRuleOverride(nil), policyHolds.overrides[operationID]...)
}

