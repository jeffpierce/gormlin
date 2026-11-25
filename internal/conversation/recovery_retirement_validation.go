package conversation

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type recoveryRetirementAttempt struct {
	Attempt       seam.SavedProviderAttempt
	CommandJSON   string
	AuthorityJSON string
}

// recoveryRefused is a Continue refusal the person can act on: a real code,
// plain words on screen, and the reason code for the log.
func recoveryRefused(code seam.Code, reason, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation,
		Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation.recovery", Type: reason}}
}

const (
	recoveryGoneText       = "This interrupted reply was already resolved. Refresh to see where the conversation stands."
	recoveryRecordText     = "The saved record of this interrupted reply is incomplete, so Gormlin cannot check it with the provider."
	recoveryUnconfirmed    = "The provider has not confirmed that this reply ended, so continuing could run it twice. Check its state again."
	recoveryReadbackFailed = "Gormlin could not read back its fresh check of this reply. Check its state again."
)

func readRetirementAttempt(ctx context.Context, request seam.RecoveryContinueRequest) (recoveryRetirementAttempt, error) {
	return readRetirementAttemptState(ctx, request, "pending")
}

// readRetirementAttemptState reads the in-process provider attempt. Its saved
// command, decision and authority must agree with each other and with the
// attempt's own accepted head: that is what names the provider turn and
// account to inspect. The page's view of the head is not consulted.
func readRetirementAttemptState(_ context.Context, request seam.RecoveryContinueRequest, expectedState string) (recoveryRetirementAttempt, error) {
	var out recoveryRetirementAttempt
	f := processFlight
	f.mu.Lock()
	saved := f.attempts[request.AttemptOperationID]
	if saved != nil {
		out.Attempt = *saved
	}
	f.mu.Unlock()
	if saved == nil {
		return out, recoveryRefused(seam.CodeConversationActionConflict, "recovery_attempt_missing", recoveryGoneText)
	}
	if out.Attempt.Command == nil || out.Attempt.Authority == nil {
		return out, recoveryRefused(seam.CodeProtocolUnqualified, "recovery_attempt_legacy", recoveryRecordText)
	}
	if out.Attempt.State != expectedState || out.Attempt.ConversationID != request.ConversationID {
		return out, recoveryRefused(seam.CodeConversationActionConflict, "recovery_attempt_scope", recoveryGoneText)
	}
	command, authority := *out.Attempt.Command, *out.Attempt.Authority
	head, generation := out.Attempt.AcceptedHead, command.ExpectedConversationGeneration
	if command.CommandID == "" || command.ConversationID != request.ConversationID || command.ConversationHeadID != head || authority.OperationID != request.AttemptOperationID || authority.Binding == (seam.BindingCoordinate{}) || authority.CredentialReferenceID == "" || authority.CredentialGeneration <= 0 || out.Attempt.Decision.SourceHead != head || out.Attempt.Decision.SourceGeneration != generation || out.Attempt.Decision.CredentialSource == "" || out.Attempt.Session.ProviderSessionID == "" || out.Attempt.Session.ProviderTurnID == "" || authority.NativeHome != out.Attempt.Decision.NativeHome {
		return out, recoveryRefused(seam.CodeProtocolUnqualified, "recovery_attempt_identity", recoveryRecordText)
	}
	if out.Attempt.Decision.Mode == seam.ContinuationResume {
		if out.Attempt.Decision.Session == nil || out.Attempt.Decision.Session.ProviderSessionID == "" || out.Attempt.Decision.Session.ProviderSessionID != out.Attempt.Session.ProviderSessionID {
			return out, recoveryRefused(seam.CodeProtocolUnqualified, "recovery_attempt_session", recoveryRecordText)
		}
	}
	if !authority.NativeHome.IsZero() && (authority.NativeHome.Validate() != nil || authority.NativeHome.AccountID != authority.Binding.AccountID) {
		return out, recoveryRefused(seam.CodeProtocolUnqualified, "recovery_attempt_native_home", recoveryRecordText)
	}
	commandJSON, _ := json.Marshal(command)
	authorityJSON, _ := json.Marshal(authority)
	out.CommandJSON, out.AuthorityJSON = string(commandJSON), string(authorityJSON)
	return out, nil
}

// readRecoveryInspection reads back the inspection the host saved for this
// attempt moments ago. It is scoped to the attempt and conversation; the head
// may have moved since, which the caller logs.
func readRecoveryInspection(_ context.Context, eventID, operationID, conversationID string) (seam.RecoveryObservation, time.Time, error) {
	f := processFlight
	f.mu.Lock()
	event := f.eventByID(seam.OpaqueID(eventID))
	var copied recoveryEvent
	if event != nil {
		copied = *event
	}
	f.mu.Unlock()
	if event == nil {
		return seam.RecoveryObservation{}, time.Time{}, recoveryRefused(seam.CodeRouteUnavailable, "recovery_inspection_missing", recoveryReadbackFailed)
	}
	if string(copied.Operation) != operationID || string(copied.Conversation) != conversationID || copied.Kind != "inspection" {
		return seam.RecoveryObservation{}, time.Time{}, recoveryRefused(seam.CodeRouteUnavailable, "recovery_inspection_scope", recoveryReadbackFailed)
	}
	observation, retirement, err := decodeRecoveryRetirementObservation(copied.Observation)
	if err != nil || retirement != nil {
		return seam.RecoveryObservation{}, time.Time{}, recoveryRefused(seam.CodeRouteUnavailable, "recovery_inspection_shape", recoveryReadbackFailed)
	}
	if copied.CreatedAt.IsZero() {
		return seam.RecoveryObservation{}, time.Time{}, recoveryRefused(seam.CodeRouteUnavailable, "recovery_inspection_time", recoveryReadbackFailed)
	}
	return observation, copied.CreatedAt, nil
}

// validateRecoveryRetirementEvidence is the duplicate-paid-turn guard: the
// host's fresh provider inspection must show the exact recorded turn as the
// remote tip, finished, on the recorded account, before the attempt is
// retired. The sibling-operation guard needs the in-process dispatch registry
// and is reported in join_needs_conv_inbox.go.
func validateRecoveryRetirementEvidence(ctx context.Context, request seam.RecoveryContinueRequest, supplied seam.RecoveryObservation, view seam.RecoveryAttemptView) (recoveryRetirementAttempt, seam.RecoveryObservation, time.Time, error) {
	none := func(err error) (recoveryRetirementAttempt, seam.RecoveryObservation, time.Time, error) {
		return recoveryRetirementAttempt{}, seam.RecoveryObservation{}, time.Time{}, err
	}
	attempt, err := readRetirementAttempt(ctx, request)
	if err != nil {
		return none(err)
	}
	if view.ObservationID == "" || view.AttemptOperationID != request.AttemptOperationID || !view.Qualified || view.Binding == nil || *view.Binding != attempt.Attempt.Authority.Binding || !reflect.DeepEqual(view.ProviderSession, attempt.Attempt.Session) || view.RemoteState != supplied.State || view.RemoteTipTurnID != supplied.TipTurnID || view.ObservedAt.IsZero() {
		return none(recoveryRefused(seam.CodeUnsafeRetry, "recovery_retirement_view", recoveryUnconfirmed))
	}
	fresh, freshAt, err := readRecoveryInspection(ctx, string(view.ObservationID), string(request.AttemptOperationID), string(request.ConversationID))
	if err != nil {
		return none(err)
	}
	obs := fresh
	if !obs.Qualified || obs.ThreadID != attempt.Attempt.Session.ProviderSessionID || obs.TurnID != attempt.Attempt.Session.ProviderTurnID || obs.TipTurnID != obs.TurnID || (obs.ThreadStatus != "idle" && obs.ThreadStatus != "notLoaded") || obs.CompletedAt == nil || *obs.CompletedAt <= 0 || obs.CredentialSource != attempt.Attempt.Decision.CredentialSource || obs.NativeHome != attempt.Attempt.Authority.NativeHome {
		return none(recoveryRefused(seam.CodeUnsafeRetry, "recovery_retirement_unqualified", recoveryUnconfirmed))
	}
	if _, _, err := recoveryRetirementOutcome(obs); err != nil {
		return none(err)
	}
	if err := requireNoSiblingDispatch(ctx, request.ConversationID, request.AttemptOperationID); err != nil {
		return none(err)
	}
	return attempt, obs, freshAt, nil
}
