package conversation

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// qualifyNativeOrphanTx validates only immutable local coordinates. It never
// opens a credential or provider and never treats a session row as terminal.
func qualifyNativeOrphanTx(_ context.Context, _ catalogReader, req seam.OrphanInspectRequest, accepted seam.Accepted, command seam.SendCommand, binding seam.BindingCoordinate, mode seam.ExecutionMode, out *orphanCandidate) error {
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
	decision, session, savedCommand, authority := saved.attempt.Decision, saved.attempt.Session, saved.attempt.Command, saved.attempt.Authority
	if authority.OperationID == "" {
		return orphanHeld("native_authority_missing", "The retained native attempt has no immutable authority coordinates.")
	}
	if savedCommand.CommandID != command.CommandID || savedCommand.ConversationID != command.ConversationID || savedCommand.ConversationHeadID != command.ConversationHeadID || savedCommand.ExpectedConversationGeneration != command.ExpectedConversationGeneration || savedCommand.MessageID != command.MessageID || savedCommand.MessageGeneration != command.MessageGeneration || savedCommand.ModelBindingID != command.ModelBindingID || savedCommand.ExecutionMode != command.ExecutionMode || !sameSendRouteIntent(savedCommand.RouteModel, command.RouteModel) || !sameRouteModelIdentity(authority.RouteModel, accepted.SelectedRouteModel) || authority.OperationID != req.OperationID || authority.TraceID != accepted.TraceID || authority.ReceiptID != accepted.ReceiptID || authority.Binding != binding || authority.Binding.AccountID != authority.NativeHome.AccountID || authority.NativeHome.Validate() != nil || authority.CredentialReferenceID == "" || authority.CredentialGeneration <= 0 || decision.NativeHome != authority.NativeHome || decision.CredentialSource == "" || (session.ProviderSessionID == "" && session.ProviderTurnID != "") {
		return orphanHeld("native_authority_mismatch", "The retained native authority does not match the accepted attempt.")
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

func sameOrphanCandidate(a, b orphanCandidate) bool { return reflect.DeepEqual(a, b) }
