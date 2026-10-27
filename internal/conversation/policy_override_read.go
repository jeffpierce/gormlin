package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// policyOverridesLocked returns the edited rules this operation's rulings
// consented to. Caller holds policyHolds.mu.
func policyOverridesLocked(operationID seam.OpaqueID) []seam.PolicyRuleOverride {
	return append([]seam.PolicyRuleOverride(nil), policyHolds.overrides[operationID]...)
}

func qualifiedPolicyRevision(view seam.UsageAttemptView, revision seam.ConfigRevision, policyID, kind string) bool {
	if sameJSON(revision, view.Attribution.ConfigRevision) {
		return true
	}
	auth := view.PolicyAuthorization
	if auth == nil || auth.SourceParkID == "" || auth.RulingCommandID == "" || !validPolicyBoundaryDigest(auth.BoundaryDigest) {
		return false
	}
	for _, override := range auth.Overrides {
		matches := kind == "count" && override.CountRule != nil && override.CountRule.PolicyID == policyID ||
			kind == "time" && override.TimeRule != nil && override.TimeRule.PolicyID == policyID ||
			kind == "money" && override.MoneyRule != nil && override.MoneyRule.PolicyID == policyID
		if matches && sameJSON(revision, override.ConfigRevision) {
			return true
		}
	}
	return false
}

// qualifyRetainedPolicyOverrides requires every override carried by an attempt
// to be one an actual ruling of this operation recorded.
func qualifyRetainedPolicyOverrides(_ context.Context, _ policyParkQueryer, view seam.UsageAttemptView) error {
	if view.PolicyAuthorization == nil || len(view.PolicyAuthorization.Overrides) == 0 {
		return nil
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	known := policyHolds.overrides[view.Attribution.OperationID]
	for _, o := range view.PolicyAuthorization.Overrides {
		found := false
		for _, k := range known {
			if sameJSON(k, o) {
				found = true
				break
			}
		}
		if !found {
			return policyParkMalformed("policy_override_not_retained", nil)
		}
	}
	return nil
}
