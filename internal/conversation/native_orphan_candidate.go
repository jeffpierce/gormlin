package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// qualifyNativeOrphanTx validates only immutable local coordinates. It never
// opens a credential or provider and never treats a session row as terminal.
func qualifyNativeOrphanTx(_ context.Context, req seam.OrphanInspectRequest, accepted seam.Accepted, command seam.SendCommand, binding seam.BindingCoordinate, mode seam.ExecutionMode, out *orphanCandidate) error {
	if mode != seam.ExecutionModeNativeAgent || binding.ExecutionMode != seam.ExecutionModeNativeAgent {
		return orphanHeld("native_candidate_required", "The retained request is not a qualified managed-native attempt.")
	}
	live.mu.Lock()
	attempt, found := live.attempts[req.OperationID]
	var saved liveAttempt
	if found {
		saved = *attempt
	}
	live.mu.Unlock()
	if !found || saved.attempt.Command.ConversationID != req.ConversationID {
		return orphanHeld("native_attempt_missing", "The retained native provider attempt is unavailable.")
	}
	if saved.head != req.ExpectedHeadID || saved.state != "pending" {
		return orphanHeld("native_attempt_not_pending", "The retained native attempt is no longer pending at this conversation head.")
	}
	decision, session, authority := saved.attempt.Decision, saved.attempt.Session, saved.attempt.Authority
	if authority.OperationID == "" {
		return orphanHeld("native_authority_missing", "The retained native attempt has no immutable authority coordinates.")
	}
	*out = func() orphanCandidate {
		copy := *out
		copy.nativeValid = true
		copy.authority = &authority
		copy.decision = decision
		copy.session = session
		return copy
	}()
	return nil
}
