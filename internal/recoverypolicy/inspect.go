package recoverypolicy

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func Classify(_ context.Context, e seam.RecoveryEvidence) seam.RecoveryAttemptView {
	a, o := e.Attempt, e.Observation
	v := seam.RecoveryAttemptView{AttemptOperationID: a.OperationID, ProviderSession: a.Session, LocalOutcome: a.LocalOutcome,
		RemoteState: o.State, RemoteTipTurnID: o.TipTurnID, ReasonCode: o.Reason, AvailableActions: []seam.RecoveryAction{"check_state"}}
	if a.Command != nil {
		v.AttemptCommandID, v.AttemptedInput, v.InputAvailable = a.Command.CommandID, &a.Command.Input, true
	}
	if a.Authority != nil {
		binding := a.Authority.Binding
		v.Binding = &binding
		v.RouteModel = a.Authority.RouteModel
	}
	v.Message = "Provider state is not reconciled. Check provider state before continuing."
	if o.State == "active" {
		v.Message = "The provider turn is still active. Continuing from saved conversation remains held."
	}
	if o.State == "missing" {
		v.Message = "The attempted provider turn was not found. Its outcome remains unresolved."
	}
	if a.State != "pending" {
		v.ReasonCode, v.AvailableActions = "attempt_already_resolved", []seam.RecoveryAction{}
		return v
	}
	if !o.Qualified {
		if o.Reason == "terminal_evidence_missing" {
			v.Message = "Provider history reports a terminal status without a completion timestamp. The original owner may still be running; check state again before continuing."
		}
		if o.Reason == "conversation_operation_active" {
			v.Message = "This conversation has an active operation; check provider state after it finishes."
		}
		if o.Reason == "saved_binding_changed" {
			v.Message = "The saved provider route changed; its attempt cannot be inspected through a substitute route."
		}
		if o.Reason == "saved_credential_unavailable" {
			v.Message = "The credential for the saved provider account is unavailable."
		}
		return v
	}
	if a.Authority == nil || e.Credential == nil {
		v.ReasonCode = "saved_affinity_unavailable"
		return v
	}
	_, captured := e.Credential.(seam.CodexProtocolCredential)
	if captured || !a.Authority.NativeHome.IsZero() || !a.Decision.NativeHome.IsZero() || !o.NativeHome.IsZero() {
		if !captured || e.Credential.AuthClass() != seam.AuthClassSubscriptionOAuth || a.Authority.Binding.RouteTypeID != "RT-OPENAI-SUBSCRIPTION-APPSERVER" || a.Authority.Binding.ExecutionMode != seam.ExecutionModeNativeAgent || a.Authority.NativeHome.Validate() != nil || a.Authority.NativeHome.AccountID != a.Authority.Binding.AccountID || a.Decision.NativeHome != a.Authority.NativeHome || o.NativeHome != a.Authority.NativeHome {
			v.ReasonCode = "saved_native_home_affinity_changed"
			return v
		}
	}
	source, ok := e.Credential.(seam.CredentialSource)
	if !ok || source.SourceIdentity() == "" || source.SourceIdentity() != a.Decision.CredentialSource || o.CredentialSource != a.Decision.CredentialSource || e.Credential.ReferenceID() != a.Authority.CredentialReferenceID || e.Credential.Generation() != a.Authority.CredentialGeneration {
		v.ReasonCode = "saved_profile_affinity_changed"
		return v
	}
	if !o.Qualified || o.ThreadID != a.Session.ProviderSessionID || o.TurnID != a.Session.ProviderTurnID || o.TipTurnID != o.TurnID {
		return v
	}
	if o.State == "active" && (o.ThreadStatus == "active" || o.ThreadStatus == "notLoaded") && a.AcceptedHead == e.Conversation.HeadID {
		v.ReasonCode = "exact_active_attempt_observed"
		v.AvailableActions = []seam.RecoveryAction{"check_state", "stop_provider"}
		v.Message = "The retained provider turn is active. You can request its stop; acknowledgment alone will not release recovery."
		return v
	}
	if o.ThreadStatus != "idle" && o.ThreadStatus != "notLoaded" {
		v.ReasonCode = "remote_thread_not_idle"
		return v
	}
	if o.State != "completed" && o.State != "interrupted" && o.State != "failed" {
		return v
	}
	if o.CompletedAt == nil || *o.CompletedAt <= 0 {
		v.ReasonCode = "terminal_evidence_missing"
		v.Message = "No durable provider completion timestamp is available. The attempt remains unresolved."
		return v
	}
	v.Qualified, v.ReasonCode = true, "terminal_attempt_reconciled"
	v.AvailableActions = []seam.RecoveryAction{"check_state", "continue_saved"}
	v.Message = "Provider attempt is terminal. You can retain its record and continue from the saved conversation with a new message."
	if o.State == "completed" {
		v.Message = "Completed at provider; not saved in this conversation. Preview it to save the reply, or continue with a new message."
		if a.Command != nil && a.AcceptedHead == e.Conversation.HeadID && a.Command.ExpectedConversationGeneration == e.Conversation.Generation {
			v.AvailableActions = append(v.AvailableActions, "preview_completed")
		}
	}
	return v
}
