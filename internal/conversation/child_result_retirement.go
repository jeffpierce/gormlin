package conversation

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// resolveRecoveryRetirementTx reads the immutable continue_saved evidence. It
// never consults the current Main route, grant state, configuration, or a
// newer conversation turn.
func resolveRecoveryRetirementTx(ctx context.Context, q catalogReader, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	stored, err := readChildSourceInvocationTx(ctx, q, producer, evidence, out.Source)
	if err != nil {
		return err
	}
	var eventConversation, eventHead, kind, observationJSON, created, actionCommand, replyJSON string
	var eventOperation string
	var eventGeneration int
	err = q.QueryRow(ctx, `SELECT operation_id,conversation_id,head_id,generation,event_kind,observation_json,created_at,action_command_id,result_json FROM provider_recovery_events WHERE event_id=?`, string(out.Source.RecoveryEventID)).Scan(&eventOperation, &eventConversation, &eventHead, &eventGeneration, &kind, &observationJSON, &created, &actionCommand, &replyJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return conversationMissing("child_result_retirement_event_missing")
	}
	if err != nil {
		return err
	}
	if eventOperation != string(out.Source.OperationID) || eventConversation != string(acceptedInvocationTarget(stored.Invocation).ConversationID) || eventHead != string(acceptedInvocationTarget(stored.Invocation).HeadID) || eventGeneration != acceptedInvocationTarget(stored.Invocation).Generation || kind != "continue_saved" || len(observationJSON) > maxJournalPayload || len(replyJSON) > maxJournalPayload {
		return admissionProtocol("child_result_retirement_event", "The recovery retirement event is outside the exact child scope.")
	}
	observation, retirement, err := decodeRecoveryRetirementObservation(observationJSON)
	if err != nil || retirement == nil || retirement.RecoveryEventID != out.Source.RecoveryEventID || retirement.QualifiedObservationID == "" || retirement.Request.AttemptOperationID != out.Source.OperationID || retirement.Request.ConversationID != acceptedInvocationTarget(stored.Invocation).ConversationID || retirement.Request.ExpectedHeadID != seam.OpaqueID(eventHead) || retirement.Request.ExpectedGeneration != eventGeneration || retirement.Request.CommandID != seam.OpaqueID(actionCommand) || retirement.ReceiptID != out.Source.ReceiptID {
		return admissionProtocol("child_result_retirement_receipt", "The recovery retirement receipt is incomplete or outside its source scope.")
	}
	retired, err := readRetirementAttemptStateTx(ctx, q, seam.RecoveryContinueRequest{ConversationID: acceptedInvocationTarget(stored.Invocation).ConversationID, ExpectedHeadID: seam.OpaqueID(eventHead), ExpectedGeneration: eventGeneration, AttemptOperationID: out.Source.OperationID}, "abandoned_terminal")
	if err != nil {
		return err
	}
	if retired.Attempt.Authority.ReceiptID != stored.Invocation.Accepted.ReceiptID || retired.Attempt.Authority.TraceID != stored.Invocation.Accepted.TraceID || retired.Attempt.Authority.Binding != stored.Invocation.Accepted.SelectedBinding {
		return admissionProtocol("child_result_retirement_authority", "The retired provider authority does not match the accepted invocation.")
	}
	if err := validateRecoveryRetirementReceipt(retirement); err != nil {
		return err
	}
	eventAt, err := time.Parse(time.RFC3339Nano, created)
	if err != nil || !eventAt.Equal(retirement.CreatedAt) {
		return admissionProtocol("child_result_retirement_time", "The recovery retirement receipt time does not match its event.")
	}
	derived, reason, err := recoveryRetirementOutcome(observation)
	if err != nil || derived != retirement.Outcome || reason != retirement.ReasonCode {
		return admissionProtocol("child_result_retirement_outcome", "The recovery retirement outcome does not match its retained provider evidence.")
	}
	reply, err := validateSavedRecoveryReply(string(out.Source.RecoveryEventID), string(out.Source.OperationID), eventConversation, eventHead, eventGeneration, kind, replyJSON)
	if err != nil || reply.CommandID != seam.OpaqueID(actionCommand) || reply.Outcome != "continued_saved" || reply.Error != nil || reply.Attempt.ObservationID != retirement.QualifiedObservationID || reply.Attempt.AttemptOperationID != out.Source.OperationID {
		return admissionProtocol("child_result_retirement_reply", "The saved recovery retirement reply is inconsistent.")
	}
	if _, _, err = readRecoveryInspectionTx(ctx, q, string(retirement.Request.ObservationID), string(out.Source.OperationID), eventConversation, eventHead, eventGeneration); err != nil {
		return err
	}
	fresh, freshAt, err := readRecoveryInspectionTx(ctx, q, string(retirement.QualifiedObservationID), string(out.Source.OperationID), eventConversation, eventHead, eventGeneration)
	if err != nil || !reflect.DeepEqual(fresh, observation) || freshAt.IsZero() {
		return admissionProtocol("child_result_retirement_fresh", "The qualified recovery inspection is not the saved action-time observation.")
	}
	if !observation.Qualified || observation.ThreadID != retired.Attempt.Session.ProviderSessionID || observation.TurnID != retired.Attempt.Session.ProviderTurnID || observation.TipTurnID != observation.TurnID || (observation.ThreadStatus != "idle" && observation.ThreadStatus != "notLoaded") || observation.CompletedAt == nil || *observation.CompletedAt <= 0 || observation.CredentialSource != retired.Attempt.Decision.CredentialSource || observation.NativeHome != retired.Attempt.Authority.NativeHome {
		return admissionProtocol("child_result_retirement_unqualified", "The saved recovery inspection is not qualified terminal evidence.")
	}
	if retired.Attempt.State != "abandoned_terminal" {
		return admissionProtocol("child_result_retirement_attempt", "The original provider attempt is not durably retired.")
	}
	var settledState string
	var active int
	if err := q.QueryRow(ctx, `SELECT state,active FROM dispatch_intents WHERE operation_id=?`, string(out.Source.OperationID)).Scan(&settledState, &active); err == nil {
		if active != 0 || settledState != "abandoned_terminal" {
			return admissionProtocol("child_result_retirement_dispatch", "The original dispatch is not durably settled.")
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		return admissionProtocol("child_result_retirement_dispatch", "The original dispatch settlement is missing.")
	} else {
		return err
	}
	out.InvocationID, out.OriginalOperationID = stored.Invocation.InvocationID, out.Source.OperationID
	out.Outcome, out.SourceObservedAt = derived, retirement.CreatedAt
	if derived == seam.OutcomeHeld {
		out.Hold = &seam.Hold{HoldID: "recovery-retirement", Reason: reason}
	}
	return nil
}
