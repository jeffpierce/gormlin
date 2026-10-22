package message

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) validateConversation(ctx context.Context, cmd seam.SendCommand) *seam.TypedError {
	if hasProviderParts(cmd.Input, 0) {
		return &seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
			Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
			Presentation: seam.PresentationPolicyHold, Message: "Provider continuation state must come from retained provider history.",
			UnderlyingCause: seam.UnderlyingCause{Source: "message.input", Type: "provider_state_in_caller_input"}}
	}
	if cmd.SchemaVersion != seam.SchemaSendCommand {
		return &seam.TypedError{
			Code: seam.CodeProtocolUnqualified, Retryability: seam.RetryNever,
			Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
			Presentation: seam.PresentationPolicyHold,
			Message:      "unrecognized schema_version for gormlin.message.send.v1",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: "schema_version_mismatch",
				Message: fmt.Sprintf("got %q", cmd.SchemaVersion)},
		}
	}

	_, failure := a.currentConversation(ctx, cmd)
	return failure
}

// Caller head/generation are observations. Only the conversation identity and
// standing owner determine which durable conversation a new send may use.
func (a *Authority) currentConversation(ctx context.Context, cmd seam.SendCommand) (seam.Conversation, *seam.TypedError) {
	transcript, err := a.store.LoadTranscript(ctx, cmd.ConversationID)
	if err != nil {
		return seam.Conversation{}, &seam.TypedError{
			Code: seam.CodeGenerationStale, Phase: seam.PhaseValidation,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
			Message: "conversation head could not be loaded",
			UnderlyingCause: seam.UnderlyingCause{Source: "seam.MessageStore", Type: "load_transcript_failed",
				Message: err.Error()},
		}
	}
	if transcript.Conversation.ConversationID != cmd.ConversationID || transcript.Conversation.StandingAgentID != cmd.StandingAgentID {
		return seam.Conversation{}, &seam.TypedError{
			Code: seam.CodeGenerationStale, Phase: seam.PhaseValidation,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
			Message: "conversation does not belong to the selected standing agent",
			UnderlyingCause: seam.UnderlyingCause{Source: "seam.MessageStore", Type: "conversation_owner_mismatch",
				Message: fmt.Sprintf("caller standing=%s conversation=%s; durable standing=%s conversation=%s",
					cmd.StandingAgentID, cmd.ConversationID, transcript.Conversation.StandingAgentID, transcript.Conversation.ConversationID)},
		}
	}

	return transcript.Conversation, nil
}

func (a *Authority) validate(ctx context.Context, cmd seam.SendCommand) (seam.BindingCoordinate, *seam.TypedError) {
	if err := a.validateConversation(ctx, cmd); err != nil {
		return seam.BindingCoordinate{}, err
	}
	binding, ok := a.catalog[cmd.ModelBindingID]
	if !ok {
		return seam.BindingCoordinate{}, &seam.TypedError{
			Code: seam.CodeBindingMissing, Retryability: seam.RetryNever,
			Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
			Presentation: seam.PresentationUserAction,
			Message:      "model_binding_id does not resolve in the catalog",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: "binding_not_found",
				Message: string(cmd.ModelBindingID)},
		}
	}
	if _, ok := a.adapters[cmd.ModelBindingID]; !ok {
		return seam.BindingCoordinate{}, &seam.TypedError{
			Code: seam.CodeBindingMissing, Retryability: seam.RetryNever,
			Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
			Presentation: seam.PresentationUserAction,
			Message:      "model_binding_id has no registered provider adapter",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: "adapter_not_registered",
				Message: string(cmd.ModelBindingID)},
		}
	}
	// execution_mode must match the binding's mode; a mismatch means the
	// referenced binding does not resolve for the requested mode, so it
	// shares ERR-BINDING-MISSING rather than inventing a separate code (the
	// F01 brief groups this check with binding existence, not model hold).
	if cmd.ExecutionMode != binding.ExecutionMode {
		return seam.BindingCoordinate{}, &seam.TypedError{
			Code: seam.CodeBindingMissing, Retryability: seam.RetryNever,
			Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
			Presentation: seam.PresentationUserAction,
			Message:      "execution_mode does not match the selected binding",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: "execution_mode_mismatch",
				Message: fmt.Sprintf("command=%s binding=%s", cmd.ExecutionMode, binding.ExecutionMode)},
		}
	}
	if binding.VendorModelID == "" {
		return seam.BindingCoordinate{}, &seam.TypedError{
			Code: seam.CodeModelSelectionHold, Phase: seam.PhaseValidation,
			Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionNone, Presentation: seam.PresentationPolicyHold,
			Message: "binding lacks an explicit vendor model",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: "vendor_model_unresolved",
				Message: string(binding.ModelBindingID)},
		}
	}

	return binding, nil
}

func expectedBindingFailure(expected *seam.BindingIntent, actual seam.BindingCoordinate, provider providerSnapshot) *seam.TypedError {
	if expected == nil {
		return nil
	}
	if !expected.Complete() {
		return &seam.TypedError{Code: seam.CodeConfigInvalid, Phase: seam.PhaseValidation,
			Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
			Message:         "The selected provider binding identity is incomplete. Refresh the model list before sending.",
			UnderlyingCause: seam.UnderlyingCause{Source: "message.binding", Type: "expected_binding_incomplete"}}
	}
	if expected.Matches(actual) {
		if provider.hasMetadata && expected.BillingLaneID == seam.OpaqueID(provider.metadata.BillingLaneID) {
			return nil
		}
		cause := "expected_binding_billing_lane_mismatch"
		if !provider.hasMetadata || provider.metadata.BillingLaneID == "" {
			cause = "expected_binding_metadata_missing"
		}
		return &seam.TypedError{Code: seam.CodeConfigInvalid, Phase: seam.PhaseValidation,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
			Message:         "The selected provider payer changed while the message was being admitted. Refresh the model list before sending.",
			UnderlyingCause: seam.UnderlyingCause{Source: "message.binding", Type: cause}}
	}
	return &seam.TypedError{Code: seam.CodeConfigInvalid, Phase: seam.PhaseValidation,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
		Message:         "The selected provider binding changed while the message was being admitted. Refresh the model list before sending.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.binding", Type: "expected_binding_mismatch"}}
}
