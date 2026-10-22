package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

func readRetirementAttemptStateTx(ctx context.Context, q catalogReader, request seam.RecoveryContinueRequest, expectedState string) (recoveryRetirementAttempt, error) {
	var out recoveryRetirementAttempt
	var decisionJSON, sessionJSON, state, conversationID, acceptedHead string
	var commandRaw, authorityRaw sql.NullString
	err := q.QueryRow(ctx, `SELECT conversation_id,accepted_head,decision_json,session_json,state,command_json,authority_json FROM provider_attempts WHERE operation_id=?`, string(request.AttemptOperationID)).Scan(&conversationID, &acceptedHead, &decisionJSON, &sessionJSON, &state, &commandRaw, &authorityRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, conversationMissing("recovery_attempt_missing")
	}
	if err != nil {
		return out, err
	}
	if !commandRaw.Valid || !authorityRaw.Valid {
		return out, admissionProtocol("recovery_attempt_legacy", "The saved provider attempt has no exact command and authority metadata.")
	}
	commandJSON, authorityJSON := commandRaw.String, authorityRaw.String
	if state != expectedState || conversationID != string(request.ConversationID) || acceptedHead != string(request.ExpectedHeadID) || request.ExpectedGeneration < 0 || len(decisionJSON) > maxJournalPayload || len(sessionJSON) > maxJournalPayload || len(commandJSON) > maxJournalPayload || len(authorityJSON) > maxJournalPayload {
		return out, admissionProtocol("recovery_attempt_scope", "The saved provider attempt is no longer an exact pending recovery owner.")
	}
	var command seam.SendCommand
	var authority seam.AttemptAuthority
	if json.Unmarshal([]byte(decisionJSON), &out.Attempt.Decision) != nil || json.Unmarshal([]byte(sessionJSON), &out.Attempt.Session) != nil || json.Unmarshal([]byte(commandJSON), &command) != nil || json.Unmarshal([]byte(authorityJSON), &authority) != nil {
		return out, admissionProtocol("recovery_attempt_corrupt", "The saved provider attempt metadata is invalid.")
	}
	out.Attempt.OperationID, out.Attempt.ConversationID, out.Attempt.AcceptedHead, out.Attempt.State = request.AttemptOperationID, request.ConversationID, request.ExpectedHeadID, state
	out.Attempt.Command, out.Attempt.Authority = &command, &authority
	out.CommandJSON, out.AuthorityJSON = commandJSON, authorityJSON
	if command.CommandID == "" || command.ConversationID != request.ConversationID || command.ConversationHeadID != request.ExpectedHeadID || command.ExpectedConversationGeneration != request.ExpectedGeneration || authority.OperationID != request.AttemptOperationID || authority.Binding == (seam.BindingCoordinate{}) || authority.CredentialReferenceID == "" || authority.CredentialGeneration <= 0 || out.Attempt.Decision.SourceHead != request.ExpectedHeadID || out.Attempt.Decision.SourceGeneration != request.ExpectedGeneration || out.Attempt.Decision.CredentialSource == "" || out.Attempt.Session.ProviderSessionID == "" || out.Attempt.Session.ProviderTurnID == "" || authority.NativeHome != out.Attempt.Decision.NativeHome {
		return out, admissionProtocol("recovery_attempt_identity", "The saved provider authority is not exact for this recovery action.")
	}
	if out.Attempt.Decision.Mode == seam.ContinuationResume {
		if out.Attempt.Decision.Session == nil || out.Attempt.Decision.Session.ProviderSessionID == "" || out.Attempt.Decision.Session.ProviderSessionID != out.Attempt.Session.ProviderSessionID {
			return out, admissionProtocol("recovery_attempt_session", "The saved resume session does not name the current provider session.")
		}
	}
	if !authority.NativeHome.IsZero() && (authority.NativeHome.Validate() != nil || authority.NativeHome.AccountID != authority.Binding.AccountID) {
		return out, admissionProtocol("recovery_attempt_native_home", "The saved native home does not match its binding.")
	}
	return out, nil
}

func readRecoveryInspectionTx(ctx context.Context, q catalogReader, eventID, operationID, conversationID, headID string, generation int) (seam.RecoveryObservation, time.Time, error) {
	var raw, created, kind, savedOperation, savedConversation, savedHead string
	var savedGeneration int
	err := q.QueryRow(ctx, `SELECT operation_id,conversation_id,head_id,generation,event_kind,observation_json,created_at FROM provider_recovery_events WHERE event_id=?`, string(eventID)).Scan(&savedOperation, &savedConversation, &savedHead, &savedGeneration, &kind, &raw, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.RecoveryObservation{}, time.Time{}, conversationMissing("recovery_inspection_missing")
	}
	if err != nil {
		return seam.RecoveryObservation{}, time.Time{}, err
	}
	if savedOperation != operationID || savedConversation != conversationID || savedHead != headID || savedGeneration != generation || kind != "inspection" {
		return seam.RecoveryObservation{}, time.Time{}, admissionProtocol("recovery_inspection_scope", "The recovery inspection is outside the exact saved attempt scope.")
	}
	observation, retirement, err := decodeRecoveryRetirementObservation(raw)
	if err != nil || retirement != nil {
		return seam.RecoveryObservation{}, time.Time{}, admissionProtocol("recovery_inspection_shape", "The recovery inspection is not a raw provider observation.")
	}
	when, err := time.Parse(time.RFC3339Nano, created)
	if err != nil || when.IsZero() {
		return seam.RecoveryObservation{}, time.Time{}, admissionProtocol("recovery_inspection_time", "The recovery inspection timestamp is invalid.")
	}
	return observation, when, nil
}

func validateRecoveryRetirementEvidence(ctx context.Context, tx *ledger.WriteTx, request seam.RecoveryContinueRequest, supplied seam.RecoveryObservation, view seam.RecoveryAttemptView) (recoveryRetirementAttempt, seam.RecoveryObservation, time.Time, error) {
	attempt, err := readRetirementAttemptTx(ctx, tx, request)
	if err != nil {
		return recoveryRetirementAttempt{}, seam.RecoveryObservation{}, time.Time{}, err
	}
	requested, _, err := readRecoveryInspectionTx(ctx, tx, string(request.ObservationID), string(request.AttemptOperationID), string(request.ConversationID), string(request.ExpectedHeadID), request.ExpectedGeneration)
	if err != nil {
		return recoveryRetirementAttempt{}, seam.RecoveryObservation{}, time.Time{}, err
	}
	if view.ObservationID == "" || view.AttemptOperationID != request.AttemptOperationID || !view.Qualified || view.Binding == nil || *view.Binding != attempt.Attempt.Authority.Binding || !reflect.DeepEqual(view.ProviderSession, attempt.Attempt.Session) || view.RemoteState != supplied.State || view.RemoteTipTurnID != supplied.TipTurnID || view.ObservedAt.IsZero() {
		return recoveryRetirementAttempt{}, seam.RecoveryObservation{}, time.Time{}, admissionProtocol("recovery_retirement_view", "The fresh recovery inspection does not match the saved provider authority.")
	}
	fresh, freshAt, err := readRecoveryInspectionTx(ctx, tx, string(view.ObservationID), string(request.AttemptOperationID), string(request.ConversationID), string(request.ExpectedHeadID), request.ExpectedGeneration)
	if err != nil {
		return recoveryRetirementAttempt{}, seam.RecoveryObservation{}, time.Time{}, err
	}
	if !reflect.DeepEqual(fresh, supplied) || !freshAt.Equal(view.ObservedAt) || reflect.DeepEqual(requested, seam.RecoveryObservation{}) {
		return recoveryRetirementAttempt{}, seam.RecoveryObservation{}, time.Time{}, admissionProtocol("recovery_retirement_fresh", "The fresh recovery inspection differs from the supplied action evidence.")
	}
	obs := fresh
	if !obs.Qualified || obs.ThreadID != attempt.Attempt.Session.ProviderSessionID || obs.TurnID != attempt.Attempt.Session.ProviderTurnID || obs.TipTurnID != obs.TurnID || (obs.ThreadStatus != "idle" && obs.ThreadStatus != "notLoaded") || obs.CompletedAt == nil || *obs.CompletedAt <= 0 || obs.CredentialSource != attempt.Attempt.Decision.CredentialSource || obs.NativeHome != attempt.Attempt.Authority.NativeHome {
		return recoveryRetirementAttempt{}, seam.RecoveryObservation{}, time.Time{}, admissionProtocol("recovery_retirement_unqualified", "The fresh recovery inspection is not an exact qualified terminal observation.")
	}
	if _, _, err := recoveryRetirementOutcome(obs); err != nil {
		return recoveryRetirementAttempt{}, seam.RecoveryObservation{}, time.Time{}, err
	}
	var competing int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM dispatch_intents WHERE conversation_id=? AND active=1 AND operation_id<>?`, string(request.ConversationID), string(request.AttemptOperationID)).Scan(&competing); err != nil {
		return recoveryRetirementAttempt{}, seam.RecoveryObservation{}, time.Time{}, err
	}
	if competing != 0 {
		return recoveryRetirementAttempt{}, seam.RecoveryObservation{}, time.Time{}, journalError(seam.CodeConversationBusy, "recovery_owned_by_sibling", "Another accepted operation owns this conversation.")
	}
	return attempt, obs, freshAt, nil
}
