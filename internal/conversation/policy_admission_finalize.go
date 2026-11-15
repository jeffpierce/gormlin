package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FinalizePolicyAdmission consumes one grant beside its new usage attempt. A
// held replacement is registered at the same moment; no admission is called a
// dispatch.
func (s *Store) FinalizePolicyAdmission(_ context.Context, view seam.UsageAttemptView, p seam.PolicyParkPreparation) error {
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	qualified, err := s.prepareLocked(view.Attribution, p)
	if err != nil {
		return err
	}
	if !sameJSON(qualified, view.PolicyAuthorization) {
		return policyParkMalformed("policy_admission_authorization_changed", nil)
	}
	if qualified == nil || !qualified.ConsumesGrant {
		if view.Outcome == "held" {
			return s.createPolicyParkLocked(view, p)
		}
		return nil
	}
	hold, g := policyHolds.holds[qualified.SourceParkID], policyHolds.rulings[qualified.RulingCommandID]
	if hold == nil || g == nil || hold.state != "ready" || g.receipt.State != "ready" {
		return policyParkMalformed("policy_ruling_state_changed", nil)
	}
	candidate := g.receipt
	candidate.AuthorizedAttemptID = view.Attribution.AttemptID
	candidate.State, candidate.Cause = "resuming", ""
	if err = retainGrantTransition(hold, g, candidate); err != nil {
		return err
	}
	hold.touch("resuming")
	if view.Outcome == "held" {
		hold.touch("superseded")
		if err = s.createPolicyParkLocked(view, p); err != nil {
			return errors.Join(unsafePolicyParkClaim("policy_grant_replacement_unconfirmed",
				"The approval was reserved, but the replacement hold could not be confirmed. The turn was stopped without sending another request."), err)
		}
		candidate.ReplacementParkID = view.Attribution.AttemptID
		candidate.State, candidate.Cause = "still_held", view.Reason
		if err = retainGrantTransition(hold, g, candidate); err != nil {
			return err
		}
	}
	s.log.Info("conversation.policy_park.grant_consumed", "module", "conversation", "park_id", hold.id, "command_id", g.receipt.CommandID,
		"operation_id", hold.operation, "attempt_id", view.Attribution.AttemptID, "park_state", hold.state, "ruling_state", g.receipt.State)
	return nil
}
