package message

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) recoveryStore() (seam.RecoveryStore, error) {
	store, ok := a.store.(seam.RecoveryStore)
	if !ok {
		return nil, fmt.Errorf("recovery store is unavailable")
	}
	return store, nil
}

func (a *Authority) recoveryBusy(conversationID seam.OpaqueID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, op := range a.inFlight {
		if op.conversationID == conversationID {
			return true
		}
	}
	return false
}

func recoveryFailure(reason, message string) *seam.TypedError {
	return &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseProvider,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationOperatorAttention, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/message.recovery", Type: reason, Message: message}}
}

// recoveryBusyFailure holds a recovery action while another operation runs in
// the conversation: a real busy code, plain words.
func recoveryBusyFailure(message string) *seam.TypedError {
	failure := recoveryFailure("conversation_operation_active", message)
	failure.Code, failure.Retryability, failure.Presentation = seam.CodeConversationBusy, seam.RetryAfterUserAction, seam.PresentationUserAction
	return failure
}

// recoveryRefusal is a typed refusal the bridge shows in plain words; the
// reason code goes to the log.
func recoveryRefusal(code seam.Code, reason, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/message.recovery", Type: reason, Message: message}}
}

func recoveryHeadMatches(c seam.Conversation, head seam.OpaqueID, generation int) bool {
	return c.HeadID == head && c.Generation == generation
}

// Only the saved binding/profile can inspect an attempt. Current selection in
// the UI cannot silently substitute a different provider or account.
func (a *Authority) observeRecovery(ctx context.Context, c seam.Conversation, attempt seam.SavedProviderAttempt, store seam.RecoveryStore) (seam.RecoveryObservation, seam.RecoveryAttemptView, error) {
	observation := seam.RecoveryObservation{ThreadID: attempt.Session.ProviderSessionID, TurnID: attempt.Session.ProviderTurnID, State: "unavailable", Reason: "saved_affinity_unavailable"}
	if attempt.State == "abandoned_unobserved" && savedManagedAttempt(attempt) {
		return a.observeAbandonedNative(ctx, c, attempt, observation, store)
	}
	var handle seam.CredentialHandle
	if savedManagedAttempt(attempt) {
		if a.recoveryBusy(c.ConversationID) {
			observation.Reason = "conversation_operation_active"
		} else if resolved, failure := a.resolveManagedRecovery(ctx, attempt); failure != nil {
			observation.Reason = failure.UnderlyingCause.Type
			if observation.Reason == "" {
				observation.Reason = "saved_managed_credential_unavailable"
			}
		} else {
			handle = resolved.Credential
			observation = resolved.Provider.Inspect(ctx, attempt, handle)
		}
	} else if a.runtime != nil {
		observation.Reason = "saved_runtime_generation_unavailable"
	} else if attempt.Authority != nil {
		binding := attempt.Authority.Binding
		current, exists := a.catalog[binding.ModelBindingID]
		resolver, inspector := a.resolvers[binding.ModelBindingID], a.recoveryInspectors[binding.ModelBindingID]
		if !exists || current != binding {
			observation.Reason = "saved_binding_changed"
		} else if resolver == nil || inspector == nil {
			observation.Reason = "recovery_route_unavailable"
		} else {
			var err error
			handle, err = resolver.Resolve(ctx)
			if err != nil {
				observation.Reason = "saved_credential_unavailable"
			} else if a.recoveryBusy(c.ConversationID) {
				observation.Reason = "conversation_operation_active"
			} else {
				observation = inspector.Inspect(ctx, attempt, handle)
			}
		}
	}
	classifier, ok := a.classifier.(seam.RecoveryClassifier)
	if !ok {
		return observation, seam.RecoveryAttemptView{}, fmt.Errorf("recovery classifier is unavailable")
	}
	view := classifier.ClassifyRecovery(ctx, seam.RecoveryEvidence{Attempt: attempt, Conversation: c, Observation: observation, Credential: handle})
	view.ObservationID, view.ObservedAt = seam.NewOpaqueID(), time.Now().UTC()
	if err := store.SaveRecoveryObservation(ctx, c, attempt.OperationID, observation, view); err != nil {
		return observation, view, err
	}
	var completedAt any
	if observation.CompletedAt != nil {
		completedAt = *observation.CompletedAt
	}
	a.log.Info("message: recovery observed", "module", "message", "operation_id", attempt.OperationID, "observation_id", view.ObservationID,
		"thread_id", observation.ThreadID, "turn_id", observation.TurnID, "tip_turn_id", observation.TipTurnID,
		"remote_state", observation.State, "thread_status", observation.ThreadStatus, "history_mode", observation.HistoryMode,
		"reported_turn_status", observation.ReportedTurnStatus, "completed_at", completedAt,
		"reason", view.ReasonCode, "qualified", view.Qualified, "available_actions", view.AvailableActions, recoveryRouteLog(view))
	return observation, view, nil
}

func (a *Authority) observeAbandonedNative(ctx context.Context, c seam.Conversation, attempt seam.SavedProviderAttempt, observation seam.RecoveryObservation, store seam.RecoveryStore) (seam.RecoveryObservation, seam.RecoveryAttemptView, error) {
	const reason = "native_local_owner_abandoned_remote_unobserved"
	observation.Reason = reason
	view := seam.RecoveryAttemptView{AttemptOperationID: attempt.OperationID, AttemptCommandID: commandID(attempt), ProviderSession: attempt.Session, LocalOutcome: attempt.State, RemoteState: "unavailable", Qualified: false, ReasonCode: reason, Message: "The local native owner was abandoned. Remote state and external effects remain unknown; provider inspection and recovery are unavailable.", AvailableActions: []seam.RecoveryAction{}}
	if attempt.Authority != nil {
		binding := attempt.Authority.Binding
		view.Binding = &binding
		view.RouteModel = attempt.Authority.RouteModel
		observation.NativeHome = attempt.Authority.NativeHome
		observation.CredentialSource = attempt.Decision.CredentialSource
	}
	view.ObservationID, view.ObservedAt = seam.NewOpaqueID(), time.Now().UTC()
	if err := store.SaveRecoveryObservation(ctx, c, attempt.OperationID, observation, view); err != nil {
		return observation, view, err
	}
	a.log.Info("message: native local-abandon recovery inspected", "module", "message", "operation_id", attempt.OperationID, "observation_id", view.ObservationID, "provider_inspection", false, "remote_outcome", "unobserved", "reason", reason,
		"thread_id", observation.ThreadID, "turn_id", observation.TurnID, recoveryRouteLog(view))
	return observation, view, nil
}

func recoveryRouteLog(view seam.RecoveryAttemptView) slog.Attr {
	if route := view.RouteModel; route != nil {
		return slog.Group("route", "account_id", route.AccountID, "route_type_id", route.RouteTypeID,
			"route_instance_id", route.RouteInstanceID, "execution_mode", route.ExecutionMode,
			"model", route.VendorModelID, "billing_lane_id", route.BillingLaneID)
	}
	if binding := view.Binding; binding != nil {
		return slog.Group("route", "account_id", binding.AccountID, "route_type_id", binding.RouteTypeID,
			"route_instance_id", binding.RouteInstanceID, "execution_mode", binding.ExecutionMode, "model", binding.VendorModelID)
	}
	return slog.Attr{}
}

func commandID(attempt seam.SavedProviderAttempt) seam.OpaqueID {
	if attempt.Command == nil {
		return ""
	}
	return attempt.Command.CommandID
}

// Managed saved identity cannot consult ambient legacy maps, even in a legacy host.
func savedManagedAttempt(a seam.SavedProviderAttempt) bool {
	return !a.Decision.NativeHome.IsZero() || (a.Authority != nil && !a.Authority.NativeHome.IsZero())
}
