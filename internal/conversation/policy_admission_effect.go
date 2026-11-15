package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// GuardPolicyEffect fences a provider effect against a pending hold or a
// requested cancellation. A cancellation never erases an already retained effect.
func (s *Store) GuardPolicyEffect(_ context.Context, view seam.UsageAttemptView) error {
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	return guardPolicyEffectLocked(view)
}

func guardPolicyEffectLocked(view seam.UsageAttemptView) error {
	auth := view.PolicyAuthorization
	if h := policyHolds.activeForOperation(view.Attribution.OperationID); h != nil {
		if h.state == "cancel_requested" {
			return journalError(seam.CodeCancelled, "policy_park_cancel_requested", "The pending conversation was cancelled.")
		}
		if auth == nil || !auth.ConsumesGrant || h.id != auth.SourceParkID || h.state != "resuming" {
			return journalError(seam.CodeConversationBusy, "policy_park_effect_fenced", "The pending conversation is awaiting its policy ruling.")
		}
	}
	if auth == nil {
		return nil
	}
	if !auth.ConsumesGrant {
		return nil
	}
	g, hold := policyHolds.rulings[auth.RulingCommandID], policyHolds.holds[auth.SourceParkID]
	if g == nil || hold == nil {
		return policyParkMalformed("policy_effect_grant_missing", nil)
	}
	if hold.operation != view.Attribution.OperationID || hold.conversation != view.Attribution.ConversationID ||
		g.receipt.ParkID != hold.id || g.receipt.OperationID != hold.operation ||
		g.receipt.AuthorizedAttemptID != view.Attribution.AttemptID ||
		(g.receipt.State != "resuming" && g.receipt.State != "resumed") ||
		(hold.state != "resuming" && hold.state != "resumed") {
		return policyParkMalformed("policy_effect_grant_attempt_changed", nil)
	}
	return nil
}

// ObservePolicyDispatch is coupled to usage's real dispatch marker. Grant
// admission alone remains resuming; it cannot manufacture a dispatched outcome.
func (s *Store) ObservePolicyDispatch(ctx context.Context, view seam.UsageAttemptView) error {
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	if err := guardPolicyEffectLocked(view); err != nil {
		return err
	}
	auth := view.PolicyAuthorization
	if auth == nil || !auth.ConsumesGrant {
		return nil
	}
	if view.EffectAt == nil || view.DispatchedAt == nil || view.FinishedAt != nil {
		return policyParkMalformed("policy_resume_dispatch_marker_missing", nil)
	}
	if g := policyHolds.rulings[auth.RulingCommandID]; g != nil && g.receipt.State == "resuming" && g.receipt.AuthorizedAttemptID == view.Attribution.AttemptID {
		candidate := g.receipt
		candidate.State, candidate.Cause = "resumed", ""
		if err := retainGrantTransition(policyHolds.holds[auth.SourceParkID], g, candidate); err != nil {
			return err
		}
	}
	if h := policyHolds.holds[auth.SourceParkID]; h != nil && h.state == "resuming" {
		h.touch("resumed")
	}
	s.log.Info("conversation.policy_park.resumed", "module", "conversation", "park_id", auth.SourceParkID,
		"command_id", auth.RulingCommandID, "attempt_id", view.Attribution.AttemptID)
	return nil
}
