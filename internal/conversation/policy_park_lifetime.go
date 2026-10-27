package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func policyParkIsActive(state string) bool {
	return state == "parked" || state == "ready" || state == "resuming" || state == "cancel_requested"
}

func validPolicyParkState(state string) bool {
	switch state {
	case "parked", "ready", "resuming", "resumed", "cancel_requested", "cancelled", "superseded", "settled":
		return true
	}
	return false
}

// EnablePolicyParks is installed by the production host before any admission.
func (s *Store) EnablePolicyParks() { s.policyParksEnabled = true }

// retainedPolicyParkTx reports whether an active hold keeps this operation's
// turn alive. The query argument is unused: holds are in-process.
func (s *Store) retainedPolicyParkTx(_ context.Context, _ policyParkQueryer, operationID seam.OpaqueID) (bool, error) {
	if !s.policyParksEnabled {
		return false, nil
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	h := policyHolds.activeForOperation(operationID)
	if h == nil {
		return false, nil
	}
	s.log.Debug("conversation.dispatch.policy_park_preserved", "module", "conversation", "operation_id", operationID,
		"attempt_id", h.id, "park_id", h.id, "park_state", h.state, "terminal_result_written", false)
	return true, nil
}

// settlePolicyParksTx ends the active hold of an operation whose dispatch
// reached a terminal outcome, and every unresolved ruling on it.
func settlePolicyParksTx(_ context.Context, _ *ledger.WriteTx, operationID, outcome string) error {
	if operationID == "" || outcome == "" || len(outcome) > 64 {
		return policyParkMalformed("policy_park_terminal_identity_invalid", nil)
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	h := policyHolds.activeForOperation(seam.OpaqueID(operationID))
	if h == nil {
		return nil
	}
	terminal := "settled"
	if outcome == string(seam.OutcomeCancelled) {
		terminal = "cancelled"
	}
	prior := h.state
	h.outcome = outcome
	h.touch(terminal)
	for _, g := range policyHolds.rulings {
		switch g.receipt.State {
		case "pending", "ready", "resuming", "cancel_requested":
			if g.receipt.ParkID == h.id {
				g.receipt.TerminalOutcome = outcome
				g.touch(terminal, outcome)
			}
		}
	}
	slogPolicy("conversation.policy_park.settled", "operation_id", operationID, "park_id", h.id,
		"from", prior, "to", terminal, "outcome", outcome)
	return nil
}
