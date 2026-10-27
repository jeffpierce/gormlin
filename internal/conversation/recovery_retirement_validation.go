package conversation

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type recoveryRetirementAttempt struct {
	Attempt       seam.SavedProviderAttempt
	CommandJSON   string
	AuthorityJSON string
}

func readRetirementAttemptTx(ctx context.Context, q catalogReader, request seam.RecoveryContinueRequest) (recoveryRetirementAttempt, error) {
	return readRetirementAttemptStateTx(ctx, q, request, "pending")
}

// readRetirementAttemptStateTx reads the in-process provider attempt. The q
// parameter is unused (wave C removes it).
func readRetirementAttemptStateTx(_ context.Context, _ catalogReader, request seam.RecoveryContinueRequest, expectedState string) (recoveryRetirementAttempt, error) {
	var out recoveryRetirementAttempt
	f := processFlight
	f.mu.Lock()
	saved := f.attempts[request.AttemptOperationID]
	if saved != nil {
		out.Attempt = *saved
	}
	f.mu.Unlock()
	if saved == nil {
		return out, conversationMissing("recovery_attempt_missing")
	}
	if out.Attempt.Command == nil || out.Attempt.Authority == nil {
		return out, admissionProtocol("recovery_attempt_legacy", "The recorded provider attempt has no exact command and authority metadata.")
	}
	if out.Attempt.State != expectedState || out.Attempt.ConversationID != request.ConversationID || out.Attempt.AcceptedHead != request.ExpectedHeadID || request.ExpectedGeneration < 0 {
		return out, admissionProtocol("recovery_attempt_scope", "The recorded provider attempt is no longer an exact pending recovery owner.")
	}
	command, authority := *out.Attempt.Command, *out.Attempt.Authority
	if command.CommandID == "" || command.ConversationID != request.ConversationID || command.ConversationHeadID != request.ExpectedHeadID || command.ExpectedConversationGeneration != request.ExpectedGeneration || authority.OperationID != request.AttemptOperationID || authority.Binding == (seam.BindingCoordinate{}) || authority.CredentialReferenceID == "" || authority.CredentialGeneration <= 0 || out.Attempt.Decision.SourceHead != request.ExpectedHeadID || out.Attempt.Decision.SourceGeneration != request.ExpectedGeneration || out.Attempt.Decision.CredentialSource == "" || out.Attempt.Session.ProviderSessionID == "" || out.Attempt.Session.ProviderTurnID == "" || authority.NativeHome != out.Attempt.Decision.NativeHome {
		return out, admissionProtocol("recovery_attempt_identity", "The recorded provider authority is not exact for this recovery action.")
	}
	if out.Attempt.Decision.Mode == seam.ContinuationResume {
		if out.Attempt.Decision.Session == nil || out.Attempt.Decision.Session.ProviderSessionID == "" || out.Attempt.Decision.Session.ProviderSessionID != out.Attempt.Session.ProviderSessionID {
			return out, admissionProtocol("recovery_attempt_session", "The recorded resume session does not name the current provider session.")
		}
	}
	if !authority.NativeHome.IsZero() && (authority.NativeHome.Validate() != nil || authority.NativeHome.AccountID != authority.Binding.AccountID) {
		return out, admissionProtocol("recovery_attempt_native_home", "The recorded native home does not match its binding.")
	}
	commandJSON, _ := json.Marshal(command)
	authorityJSON, _ := json.Marshal(authority)
	out.CommandJSON, out.AuthorityJSON = string(commandJSON), string(authorityJSON)
	return out, nil
}

func readRecoveryInspectionTx(_ context.Context, _ catalogReader, eventID, operationID, conversationID, headID string, generation int) (seam.RecoveryObservation, time.Time, error) {
	f := processFlight
	f.mu.Lock()
	event := f.eventByID(seam.OpaqueID(eventID))
	var copied recoveryEvent
	if event != nil {
		copied = *event
	}
	f.mu.Unlock()
	if event == nil {
		return seam.RecoveryObservation{}, time.Time{}, conversationMissing("recovery_inspection_missing")
	}
	if string(copied.Operation) != operationID || string(copied.Conversation) != conversationID || string(copied.Head) != headID || copied.Generation != generation || copied.Kind != "inspection" {
		return seam.RecoveryObservation{}, time.Time{}, admissionProtocol("recovery_inspection_scope", "The recovery inspection is outside the exact recorded attempt scope.")
	}
	observation, retirement, err := decodeRecoveryRetirementObservation(copied.Observation)
	if err != nil || retirement != nil {
		return seam.RecoveryObservation{}, time.Time{}, admissionProtocol("recovery_inspection_shape", "The recovery inspection is not a raw provider observation.")
	}
	if copied.CreatedAt.IsZero() {
		return seam.RecoveryObservation{}, time.Time{}, admissionProtocol("recovery_inspection_time", "The recovery inspection timestamp is invalid.")
	}
	return observation, copied.CreatedAt, nil
}

// validateRecoveryRetirementEvidence checks the fresh inspection against the
// recorded attempt. The sibling-operation guard needs the in-process dispatch
// registry and is reported in join_needs_conv_inbox.go.
func validateRecoveryRetirementEvidence(ctx context.Context, _ *ledger.WriteTx, request seam.RecoveryContinueRequest, supplied seam.RecoveryObservation, view seam.RecoveryAttemptView) (recoveryRetirementAttempt, seam.RecoveryObservation, time.Time, error) {
	none := func(err error) (recoveryRetirementAttempt, seam.RecoveryObservation, time.Time, error) {
		return recoveryRetirementAttempt{}, seam.RecoveryObservation{}, time.Time{}, err
	}
	attempt, err := readRetirementAttemptTx(ctx, nil, request)
	if err != nil {
		return none(err)
	}
	requested, _, err := readRecoveryInspectionTx(ctx, nil, string(request.ObservationID), string(request.AttemptOperationID), string(request.ConversationID), string(request.ExpectedHeadID), request.ExpectedGeneration)
	if err != nil {
		return none(err)
	}
	if view.ObservationID == "" || view.AttemptOperationID != request.AttemptOperationID || !view.Qualified || view.Binding == nil || *view.Binding != attempt.Attempt.Authority.Binding || !reflect.DeepEqual(view.ProviderSession, attempt.Attempt.Session) || view.RemoteState != supplied.State || view.RemoteTipTurnID != supplied.TipTurnID || view.ObservedAt.IsZero() {
		return none(admissionProtocol("recovery_retirement_view", "The fresh recovery inspection does not match the recorded provider authority."))
	}
	fresh, freshAt, err := readRecoveryInspectionTx(ctx, nil, string(view.ObservationID), string(request.AttemptOperationID), string(request.ConversationID), string(request.ExpectedHeadID), request.ExpectedGeneration)
	if err != nil {
		return none(err)
	}
	if !reflect.DeepEqual(fresh, supplied) || !freshAt.Equal(view.ObservedAt) || reflect.DeepEqual(requested, seam.RecoveryObservation{}) {
		return none(admissionProtocol("recovery_retirement_fresh", "The fresh recovery inspection differs from the supplied action evidence."))
	}
	obs := fresh
	if !obs.Qualified || obs.ThreadID != attempt.Attempt.Session.ProviderSessionID || obs.TurnID != attempt.Attempt.Session.ProviderTurnID || obs.TipTurnID != obs.TurnID || (obs.ThreadStatus != "idle" && obs.ThreadStatus != "notLoaded") || obs.CompletedAt == nil || *obs.CompletedAt <= 0 || obs.CredentialSource != attempt.Attempt.Decision.CredentialSource || obs.NativeHome != attempt.Attempt.Authority.NativeHome {
		return none(admissionProtocol("recovery_retirement_unqualified", "The fresh recovery inspection is not an exact qualified terminal observation."))
	}
	if _, _, err := recoveryRetirementOutcome(obs); err != nil {
		return none(err)
	}
	if err := requireNoSiblingDispatch(ctx, request.ConversationID, request.AttemptOperationID); err != nil {
		return none(err)
	}
	return attempt, obs, freshAt, nil
}
