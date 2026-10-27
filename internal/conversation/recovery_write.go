package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) SaveRecoveryObservation(_ context.Context, c seam.Conversation, attemptID seam.OpaqueID, observation seam.RecoveryObservation, view seam.RecoveryAttemptView) error {
	raw, err := json.Marshal(observation)
	if err != nil {
		return err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, &recoveryEvent{ID: view.ObservationID, Operation: attemptID, Conversation: c.ConversationID, Head: c.HeadID,
		Generation: c.Generation, Kind: "inspection", Observation: string(raw), CreatedAt: view.ObservedAt})
	s.log.Info("conversation.recovery.inspection_saved", "module", "conversation", "operation_id", attemptID, "observation_id", view.ObservationID, "remote_state", observation.State)
	return nil
}

func (s *Store) RetireProviderAttempt(ctx context.Context, request seam.RecoveryContinueRequest, observation seam.RecoveryObservation, view seam.RecoveryAttemptView) (seam.RecoveryContinueReply, error) {
	reply := seam.RecoveryContinueReply{CommandID: request.CommandID, Outcome: "held", ConversationID: request.ConversationID, Attempt: view}
	if prior, err := readRecoveryActionTx(ctx, nil, request); err != nil {
		return reply, err
	} else if prior != nil {
		return *prior, nil
	}
	head, err := readHead(ctx, nil, string(request.ConversationID))
	if err != nil {
		return reply, err
	}
	reply.HeadID, reply.Generation = seam.OpaqueID(head.HeadID), int(head.Generation)
	if reply.HeadID != request.ExpectedHeadID || reply.Generation != request.ExpectedGeneration {
		return reply, errors.New("recovery conversation head changed")
	}
	_, observation, _, err = validateRecoveryRetirementEvidence(ctx, nil, request, observation, view)
	if err != nil {
		return reply, err
	}
	if err = s.SetProviderAttemptState(request.AttemptOperationID, "abandoned_terminal"); err != nil {
		return reply, err
	}
	if err = settleDispatchIntentTx(ctx, nil, string(request.AttemptOperationID), "abandoned_terminal"); err != nil {
		return reply, err
	}
	reply.RecoveryEventID, reply.Outcome = seam.NewOpaqueID(), "continued_saved"
	reply.Attempt.AvailableActions = []string{}
	reply.Attempt.Message = "Attempt retained. Your next message starts from the saved conversation in a new provider context."
	now := time.Now().UTC()
	derived, reason, err := recoveryRetirementOutcome(observation)
	if err != nil {
		return reply, err
	}
	retirement := &recoveryRetirementReceipt{SchemaVersion: recoveryRetirementSchema, ReceiptID: seam.NewOpaqueID(), RecoveryEventID: reply.RecoveryEventID, Request: request, QualifiedObservationID: view.ObservationID, CreatedAt: now, Outcome: derived, ReasonCode: reason}
	if err := validateRecoveryRetirementReceipt(retirement); err != nil {
		return reply, err
	}
	observationJSON, err := marshalRecoveryRetirementObservation(observation, retirement)
	if err != nil {
		return reply, err
	}
	replyJSON, err := json.Marshal(reply)
	if err != nil {
		return reply, err
	}
	f := s.flight()
	f.mu.Lock()
	f.events = append(f.events, &recoveryEvent{ID: reply.RecoveryEventID, Operation: request.AttemptOperationID, Conversation: seam.OpaqueID(head.ConversationID), Head: seam.OpaqueID(head.HeadID),
		Generation: int(head.Generation), Kind: "continue_saved", Observation: string(observationJSON), CreatedAt: now, ActionCommand: request.CommandID, Result: string(replyJSON)})
	f.grants[request.ConversationID] = &recoveryGrant{RecoveryGrant: seam.RecoveryGrant{EventID: reply.RecoveryEventID, HeadID: seam.OpaqueID(head.HeadID),
		Generation: int(head.Generation), Binding: *view.Binding, CredentialSource: observation.CredentialSource, NativeHome: observation.NativeHome},
		conversation: request.ConversationID, state: "pending"}
	f.mu.Unlock()
	s.log.Info("conversation.recovery_retirement.persisted", "module", "conversation", "code", "recovery_retirement_persisted", "receipt", true,
		"operation_id", request.AttemptOperationID, "command_id", request.CommandID, "recovery_event_id", reply.RecoveryEventID,
		"retirement_receipt_id", retirement.ReceiptID, "conversation_id", request.ConversationID, "head_id", request.ExpectedHeadID,
		"generation", request.ExpectedGeneration, "qualified_observation_id", retirement.QualifiedObservationID,
		"remote_state", observation.State, "outcome", retirement.Outcome)
	return reply, nil
}

// consumeRecoveryGrant marks the pending grant named by a continuation receipt
// as used by this operation. The tx parameter is unused (wave C removes it).
func consumeRecoveryGrant(_ context.Context, _ *ledger.WriteTx, operationID string, receiptJSON json.RawMessage) error {
	var receipt seam.Receipt
	if err := json.Unmarshal(receiptJSON, &receipt); err != nil {
		return err
	}
	if receipt.Continuation == nil || receipt.Continuation.RecoveryEventID == "" {
		return nil
	}
	f := processFlight
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, g := range f.grants {
		if g.EventID == receipt.Continuation.RecoveryEventID && g.state == "pending" {
			g.state, g.consumedBy = "consumed", operationID
			return nil
		}
	}
	return errors.New("native recovery grant changed before commit")
}
