package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const recoveryRetirementSchema = "gormlin.message.recovery-retirement.v1"

const recoveryUnconfirmed = "The provider has not confirmed that this reply ended, so continuing could run it twice. Check its state again."

// recoveryRefused is a Continue refusal the person can act on: a real code,
// plain words on screen, and the reason code for the log.
func recoveryRefused(code seam.Code, reason, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation,
		Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation.recovery", Type: reason}}
}

// recoveryRetirementReceipt is deliberately conversation-private. It is a
// receipt for a local recovery action, never a provider operation receipt.
type recoveryRetirementReceipt struct {
	SchemaVersion          string                       `json:"schema_version"`
	ReceiptID              seam.OpaqueID                `json:"receipt_id"`
	RecoveryEventID        seam.OpaqueID                `json:"recovery_event_id"`
	Request                seam.RecoveryContinueRequest `json:"request"`
	QualifiedObservationID seam.OpaqueID                `json:"qualified_observation_id"`
	CreatedAt              time.Time                    `json:"created_at"`
	Outcome                seam.Outcome                 `json:"outcome"`
	ReasonCode             string                       `json:"reason_code,omitempty"`
}

// The anonymous observation keeps every old RecoveryObservation field at the
// top level. Extra JSON is ignored by old readers, so old grants keep working.
type recoveryObservationEnvelope struct {
	seam.RecoveryObservation
	Retirement *recoveryRetirementReceipt `json:"recovery_retirement,omitempty"`
}

func marshalRecoveryRetirementObservation(observation seam.RecoveryObservation, receipt *recoveryRetirementReceipt) ([]byte, error) {
	raw, err := json.Marshal(recoveryObservationEnvelope{RecoveryObservation: observation, Retirement: receipt})
	if err != nil {
		return nil, err
	}
	if len(raw) > maxJournalPayload {
		return nil, admissionProtocol("recovery_retirement_bounds", "The recovery retirement observation exceeds its durable bound.")
	}
	return raw, nil
}

func decodeRecoveryRetirementObservation(raw string) (seam.RecoveryObservation, *recoveryRetirementReceipt, error) {
	if len(raw) > maxJournalPayload {
		return seam.RecoveryObservation{}, nil, admissionProtocol("recovery_retirement_bounds", "The recovery observation exceeds its read bound.")
	}
	var envelope recoveryObservationEnvelope
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return seam.RecoveryObservation{}, nil, admissionProtocol("recovery_observation_corrupt", "The saved recovery observation is invalid.")
	}
	return envelope.RecoveryObservation, envelope.Retirement, nil
}

func validateRecoveryRetirementReceipt(receipt *recoveryRetirementReceipt) error {
	if receipt == nil || receipt.SchemaVersion != recoveryRetirementSchema ||
		!boundedIdentity(string(receipt.ReceiptID), 512) || !boundedIdentity(string(receipt.RecoveryEventID), 512) ||
		!boundedIdentity(string(receipt.QualifiedObservationID), 512) || receipt.CreatedAt.IsZero() ||
		receipt.Request.CommandID == "" || receipt.Request.ConversationID == "" || receipt.Request.AttemptOperationID == "" ||
		!boundedIdentity(string(receipt.Request.CommandID), 512) || !boundedIdentity(string(receipt.Request.ConversationID), 512) ||
		!boundedIdentity(string(receipt.Request.AttemptOperationID), 512) || receipt.Outcome == "" {
		return admissionProtocol("recovery_retirement_receipt", "The recovery retirement receipt is incomplete.")
	}
	if receipt.Outcome != seam.OutcomeCancelled && receipt.Outcome != seam.OutcomeFailed && receipt.Outcome != seam.OutcomeHeld {
		return admissionProtocol("recovery_retirement_outcome", "The recovery retirement outcome is invalid.")
	}
	if receipt.Outcome == seam.OutcomeHeld && receipt.ReasonCode != "completed_reply_not_adopted" {
		return admissionProtocol("recovery_retirement_reason", "The completed recovery retirement reason is invalid.")
	}
	if receipt.Outcome != seam.OutcomeHeld && receipt.ReasonCode != "" {
		return admissionProtocol("recovery_retirement_reason", "A non-held recovery retirement has an unexpected reason.")
	}
	return nil
}

func recoveryRetirementOutcome(observation seam.RecoveryObservation) (seam.Outcome, string, error) {
	switch observation.State {
	case "interrupted":
		return seam.OutcomeCancelled, "", nil
	case "failed":
		return seam.OutcomeFailed, "", nil
	case "completed":
		return seam.OutcomeHeld, "completed_reply_not_adopted", nil
	default:
		return "", "", recoveryRefused(seam.CodeUnsafeRetry, "recovery_retirement_state", recoveryUnconfirmed)
	}
}

func validateSavedRecoveryReply(kind, raw string) (seam.RecoveryContinueReply, error) {
	if kind != "continue_saved" || len(raw) == 0 || len(raw) > maxJournalPayload {
		return seam.RecoveryContinueReply{}, admissionProtocol("recovery_action_event", "The saved recovery action is not a valid continuation result.")
	}
	var reply seam.RecoveryContinueReply
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		return seam.RecoveryContinueReply{}, admissionProtocol("recovery_action_reply", "The saved recovery action result is invalid.")
	}
	return reply, nil
}

func readRecoveryAction(_ context.Context, request seam.RecoveryContinueRequest) (*seam.RecoveryContinueReply, error) {
	f := processFlight
	f.mu.Lock()
	event := f.eventByCommand(request.CommandID)
	var saved recoveryEvent
	if event != nil {
		saved = *event
	}
	f.mu.Unlock()
	if event == nil {
		return nil, nil
	}
	reply, err := validateSavedRecoveryReply(saved.Kind, saved.Result)
	if err != nil {
		return nil, err
	}
	if reply.Outcome != "continued_saved" || reply.Error != nil {
		return nil, admissionProtocol("recovery_action_reply", "The saved recovery action is not a successful continuation save.")
	}
	if _, retirement, err := decodeRecoveryRetirementObservation(saved.Observation); err != nil {
		return nil, err
	} else if retirement != nil {
		if err := validateRecoveryRetirementReceipt(retirement); err != nil {
			return nil, err
		}
	}
	return &reply, nil
}
