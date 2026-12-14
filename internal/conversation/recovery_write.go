package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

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
	if prior, err := readRecoveryAction(ctx, request); err != nil {
		return reply, err
	} else if prior != nil {
		return *prior, nil
	}
	head, err := readHead(ctx, string(request.ConversationID))
	if err != nil {
		return reply, err
	}
	reply.HeadID, reply.Generation = seam.OpaqueID(head.HeadID), int(head.Generation)
	// The head the inspection was taken at may have moved since (another reply
	// committed). Retiring this attempt does not depend on it: the grant below
	// names the head read here, and the fresh inspection proves the provider
	// turn ended. Log the move; do not refuse.
	if reply.HeadID != request.HeadID || reply.Generation != request.Generation {
		s.log.Info("conversation.recovery_retirement.head_moved", "module", "conversation", "decision", "retire_at_current_head",
			"operation_id", request.AttemptOperationID, "command_id", request.CommandID, "conversation_id", request.ConversationID,
			"inspected_head_id", request.HeadID, "inspected_generation", request.Generation, "head_id", reply.HeadID, "generation", reply.Generation)
	}
	// The message owner's fresh provider inspection qualified this attempt
	// before calling (recoverypolicy.Classify: the exact turn is the remote
	// tip and finished, on the saved account); it is not checked again here.
	// What is checked is what the writes below need: an outcome for the
	// retirement receipt and a route for the grant.
	derived, reason, err := recoveryRetirementOutcome(observation)
	if err != nil {
		return reply, err
	}
	if view.Binding == nil {
		return reply, errors.New("conversation: the recovery view names no route for the next message")
	}
	if err = s.SetProviderAttemptState(request.AttemptOperationID, "abandoned_terminal"); err != nil {
		return reply, err
	}
	if err = settleDispatchIntent(ctx, string(request.AttemptOperationID), "abandoned_terminal"); err != nil {
		return reply, err
	}
	reply.RecoveryEventID, reply.Outcome = seam.NewOpaqueID(), "continued_saved"
	reply.Attempt.AvailableActions = []seam.RecoveryAction{}
	reply.Attempt.Message = "Attempt retained. Your next message starts from the saved conversation in a new provider context."
	now := time.Now().UTC()
	retirement := &recoveryRetirementReceipt{SchemaVersion: recoveryRetirementSchema, ReceiptID: seam.NewOpaqueID(), RecoveryEventID: reply.RecoveryEventID, Request: request, QualifiedObservationID: view.ObservationID, CreatedAt: now, Outcome: derived, ReasonCode: reason}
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
		"retirement_receipt_id", retirement.ReceiptID, "conversation_id", request.ConversationID, "head_id", head.HeadID,
		"generation", head.Generation, "qualified_observation_id", retirement.QualifiedObservationID,
		"remote_state", observation.State, "outcome", retirement.Outcome)
	return reply, nil
}
