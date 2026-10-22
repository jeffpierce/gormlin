package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const recoveryRetirementSchema = "gormlin.message.recovery-retirement.v1"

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
		receipt.Request.CommandID == "" || receipt.Request.ConversationID == "" || receipt.Request.ExpectedHeadID == "" ||
		receipt.Request.AttemptOperationID == "" || receipt.Request.ObservationID == "" ||
		!boundedIdentity(string(receipt.Request.CommandID), 512) || !boundedIdentity(string(receipt.Request.ConversationID), 512) ||
		!boundedIdentity(string(receipt.Request.ExpectedHeadID), 512) || !boundedIdentity(string(receipt.Request.AttemptOperationID), 512) ||
		!boundedIdentity(string(receipt.Request.ObservationID), 512) || receipt.Outcome == "" {
		return admissionProtocol("recovery_retirement_receipt", "The recovery retirement receipt is incomplete.")
	}
	if receipt.ReceiptID == receipt.RecoveryEventID || receipt.ReceiptID == receipt.Request.CommandID || receipt.ReceiptID == receipt.Request.AttemptOperationID {
		return admissionProtocol("recovery_retirement_identity", "The recovery retirement receipt identity is not distinct.")
	}
	if receipt.Request.ExpectedGeneration < 0 || receipt.Outcome != seam.OutcomeCancelled && receipt.Outcome != seam.OutcomeFailed && receipt.Outcome != seam.OutcomeHeld {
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
		return "", "", admissionProtocol("recovery_retirement_state", "The recovery observation is not a supported terminal state.")
	}
}

func recoveryActionConflict() error {
	return admissionConflict("recovery_action_changed", "This recovery command identity was already used with a different request.")
}

func validateSavedRecoveryReply(eventID, operationID, conversationID, headID string, generation int, kind, raw string) (seam.RecoveryContinueReply, error) {
	if kind != "continue_saved" || len(raw) == 0 || len(raw) > maxJournalPayload {
		return seam.RecoveryContinueReply{}, admissionProtocol("recovery_action_event", "The saved recovery action is not a valid continuation result.")
	}
	var reply seam.RecoveryContinueReply
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		return seam.RecoveryContinueReply{}, admissionProtocol("recovery_action_reply", "The saved recovery action result is invalid.")
	}
	if reply.RecoveryEventID != seam.OpaqueID(eventID) || reply.ConversationID != seam.OpaqueID(conversationID) ||
		reply.Attempt.AttemptOperationID != seam.OpaqueID(operationID) || reply.HeadID != seam.OpaqueID(headID) || reply.Generation != generation ||
		reply.CommandID == "" || !boundedIdentity(string(reply.CommandID), 512) {
		return seam.RecoveryContinueReply{}, admissionProtocol("recovery_action_association", "The saved recovery action result is inconsistent.")
	}
	return reply, nil
}

func readRecoveryActionTx(ctx context.Context, q catalogReader, request seam.RecoveryContinueRequest) (*seam.RecoveryContinueReply, error) {
	var eventID, operationID, conversationID, headID, kind, replyRaw, observationRaw string
	var generation int
	err := q.QueryRow(ctx, `SELECT event_id,operation_id,conversation_id,head_id,generation,event_kind,result_json,observation_json FROM provider_recovery_events WHERE action_command_id=?`, string(request.CommandID)).Scan(&eventID, &operationID, &conversationID, &headID, &generation, &kind, &replyRaw, &observationRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if kind != "continue_saved" {
		return nil, admissionConflict("recovery_action_kind", "This command identity belongs to another recovery action.")
	}
	reply, err := validateSavedRecoveryReply(eventID, operationID, conversationID, headID, generation, kind, replyRaw)
	if err != nil {
		return nil, err
	}
	if reply.CommandID != request.CommandID {
		return nil, admissionProtocol("recovery_action_command", "The saved recovery action result names a different command.")
	}
	if reply.Outcome != "continued_saved" || reply.Error != nil {
		return nil, admissionProtocol("recovery_action_reply", "The saved recovery action is not a successful continuation save.")
	}
	observation, retirement, err := decodeRecoveryRetirementObservation(observationRaw)
	if err != nil {
		return nil, err
	}
	if retirement != nil {
		if err := validateRecoveryRetirementReceipt(retirement); err != nil {
			return nil, err
		}
		if retirement.RecoveryEventID != seam.OpaqueID(eventID) || retirement.Request != request {
			return nil, recoveryActionConflict()
		}
		if retirement.Request.ConversationID != seam.OpaqueID(conversationID) || retirement.Request.AttemptOperationID != seam.OpaqueID(operationID) || retirement.Request.ExpectedHeadID != seam.OpaqueID(headID) || retirement.Request.ExpectedGeneration != generation || retirement.QualifiedObservationID != reply.Attempt.ObservationID {
			return nil, admissionProtocol("recovery_retirement_association", "The saved recovery retirement request differs from its event and reply.")
		}
		derived, reason, err := recoveryRetirementOutcome(observation)
		if err != nil || derived != retirement.Outcome || reason != retirement.ReasonCode {
			return nil, admissionProtocol("recovery_retirement_outcome", "The saved recovery retirement evidence does not match its outcome.")
		}
	} else if request.ConversationID != seam.OpaqueID(conversationID) || request.AttemptOperationID != seam.OpaqueID(operationID) {
		// Legacy rows have no saved full request. Preserve their old narrow
		// replay coordinates, but never manufacture retirement metadata.
		return nil, recoveryActionConflict()
	}
	return &reply, nil
}
