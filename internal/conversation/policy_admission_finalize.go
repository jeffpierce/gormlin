package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// FinalizePolicyAdmissionTx consumes one grant beside its new usage attempt. A
// held replacement is registered at the same moment; no admission is called a
// dispatch.
func (s *Store) FinalizePolicyAdmissionTx(_ context.Context, _ *ledger.WriteTx, view seam.UsageAttemptView, p seam.PolicyParkPreparation) error {
	if s == nil || !s.policyParksEnabled {
		return policyParkMalformed("policy_admission_owner_invalid", nil)
	}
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
	if view.Outcome == "held" {
		hold.touch("superseded")
		if err = s.createPolicyParkLocked(view, p); err != nil {
			return err
		}
		g.receipt.ReplacementParkID = view.Attribution.AttemptID
		g.touch("still_held", view.Reason)
	} else {
		hold.touch("resuming")
		g.touch("resuming", "")
	}
	g.receipt.AuthorizedAttemptID = view.Attribution.AttemptID
	s.log.Info("conversation.policy_park.grant_consumed", "module", "conversation", "park_id", hold.id, "command_id", g.receipt.CommandID,
		"operation_id", hold.operation, "attempt_id", view.Attribution.AttemptID, "park_state", hold.state, "ruling_state", g.receipt.State)
	return nil
}
