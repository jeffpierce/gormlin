package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// GuardPolicyEffectTx fences a provider effect against a pending hold or a
// requested cancellation. A cancellation never erases an already retained effect.
func (s *Store) GuardPolicyEffectTx(ctx context.Context, _ *ledger.WriteTx, view seam.UsageAttemptView) error {
	if s == nil || !s.policyParksEnabled {
		return policyParkMalformed("policy_effect_owner_invalid", nil)
	}
	if err := s.requireCurrentPolicyExecutorTx(ctx, nil, view.Attribution.OperationID); err != nil {
		return err
	}
	if err := qualifyRetainedPolicyOverrides(ctx, nil, view); err != nil {
		return err
	}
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
		if auth.SendOnce || (auth.Action != seam.PolicyParkRaise && auth.Action != seam.PolicyParkSendOnce) || (len(auth.Overrides) == 0 && auth.Provider == nil) {
			return policyParkMalformed("policy_inherited_permission_invalid", nil)
		}
		return nil
	}
	g, hold := policyHolds.rulings[auth.RulingCommandID], policyHolds.holds[auth.SourceParkID]
	if g == nil || hold == nil {
		return policyParkMalformed("policy_effect_grant_missing", nil)
	}
	if g.receipt.ParkID != auth.SourceParkID || g.receipt.OperationID != view.Attribution.OperationID ||
		g.receipt.AuthorizedAttemptID != view.Attribution.AttemptID || hold.checkpoint.BoundaryDigest != auth.BoundaryDigest ||
		g.receipt.Action != auth.Action || auth.SendOnce != (auth.Action == seam.PolicyParkSendOnce) ||
		(g.receipt.State != "resuming" && g.receipt.State != "resumed") {
		return policyParkMalformed("policy_effect_grant_mismatch", nil)
	}
	return nil
}

// ObservePolicyDispatchTx is coupled to usage's real dispatch marker. Grant
// admission alone remains resuming; it cannot manufacture a dispatched outcome.
func (s *Store) ObservePolicyDispatchTx(ctx context.Context, tx *ledger.WriteTx, view seam.UsageAttemptView) error {
	if err := s.GuardPolicyEffectTx(ctx, tx, view); err != nil {
		return err
	}
	auth := view.PolicyAuthorization
	if auth == nil || !auth.ConsumesGrant {
		return nil
	}
	if view.EffectAt == nil || view.DispatchedAt == nil || view.FinishedAt != nil {
		return policyParkMalformed("policy_resume_dispatch_marker_missing", nil)
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	if g := policyHolds.rulings[auth.RulingCommandID]; g != nil && g.receipt.State == "resuming" && g.receipt.AuthorizedAttemptID == view.Attribution.AttemptID {
		g.touch("resumed", "")
	}
	if h := policyHolds.holds[auth.SourceParkID]; h != nil && h.state == "resuming" {
		h.touch("resumed")
	}
	s.log.Info("conversation.policy_park.resumed", "module", "conversation", "park_id", auth.SourceParkID,
		"command_id", auth.RulingCommandID, "attempt_id", view.Attribution.AttemptID)
	return nil
}
