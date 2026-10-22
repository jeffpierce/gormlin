package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func (s *Store) SaveRecoveryObservation(ctx context.Context, c seam.Conversation, attemptID seam.OpaqueID, observation seam.RecoveryObservation, view seam.RecoveryAttemptView) error {
	raw, err := json.Marshal(observation)
	if err != nil {
		return err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `INSERT INTO provider_recovery_events(event_id, operation_id, conversation_id, head_id, generation, event_kind, observation_json, created_at) VALUES(?,?,?,?,?,'inspection',?,?)`, string(view.ObservationID), string(attemptID), string(c.ConversationID), string(c.HeadID), c.Generation, string(raw), view.ObservedAt.Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RetireProviderAttempt(ctx context.Context, request seam.RecoveryContinueRequest, observation seam.RecoveryObservation, view seam.RecoveryAttemptView) (seam.RecoveryContinueReply, error) {
	reply := seam.RecoveryContinueReply{CommandID: request.CommandID, Outcome: "held", ConversationID: request.ConversationID, Attempt: view}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return reply, err
	}
	defer tx.Rollback()
	if prior, err := readRecoveryActionTx(ctx, tx, request); err != nil {
		return reply, err
	} else if prior != nil {
		return *prior, nil
	}
	head, err := readHead(ctx, tx, string(request.ConversationID))
	if err != nil {
		return reply, err
	}
	reply.HeadID, reply.Generation = seam.OpaqueID(head.HeadID), int(head.Generation)
	if reply.HeadID != request.ExpectedHeadID || reply.Generation != request.ExpectedGeneration {
		return reply, errors.New("recovery conversation head changed")
	}
	_, observation, _, err = validateRecoveryRetirementEvidence(ctx, tx, request, observation, view)
	if err != nil {
		return reply, err
	}
	result, err := tx.Exec(ctx, `UPDATE provider_attempts SET state = 'abandoned_terminal' WHERE operation_id = ? AND conversation_id = ? AND state = 'pending'`, string(request.AttemptOperationID), head.ConversationID)
	if err != nil {
		return reply, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return reply, err
	}
	if count != 1 {
		return reply, errors.New("recovery attempt is no longer pending")
	}
	if err := settleDispatchIntentTx(ctx, tx, string(request.AttemptOperationID), "abandoned_terminal"); err != nil {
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
	_, err = tx.Exec(ctx, `INSERT INTO provider_recovery_events(event_id, operation_id, conversation_id, head_id, generation, event_kind, observation_json, created_at, action_command_id, result_json) VALUES(?,?,?,?,?,'continue_saved',?,?,?,?)`, string(reply.RecoveryEventID), string(request.AttemptOperationID), head.ConversationID, head.HeadID, head.Generation, string(observationJSON), now.Format(time.RFC3339Nano), string(request.CommandID), string(replyJSON))
	if err != nil {
		return reply, err
	}
	bindingJSON, err := json.Marshal(view.Binding)
	if err != nil {
		return reply, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO provider_recovery_grants(conversation_id,event_id,head_id,generation,binding_json,credential_source,state) VALUES(?,?,?,?,?,?,'pending') ON CONFLICT(conversation_id) DO UPDATE SET event_id=excluded.event_id,head_id=excluded.head_id,generation=excluded.generation,binding_json=excluded.binding_json,credential_source=excluded.credential_source,state='pending',consumed_by=NULL`, head.ConversationID, string(reply.RecoveryEventID), head.HeadID, head.Generation, string(bindingJSON), observation.CredentialSource)
	if err != nil {
		return reply, err
	}
	if err := tx.Commit(); err != nil {
		return reply, err
	}
	s.log.Info("conversation.recovery_retirement.persisted", "module", "conversation", "code", "recovery_retirement_persisted", "receipt", true,
		"operation_id", request.AttemptOperationID, "command_id", request.CommandID, "recovery_event_id", reply.RecoveryEventID,
		"retirement_receipt_id", retirement.ReceiptID, "conversation_id", request.ConversationID, "head_id", request.ExpectedHeadID,
		"generation", request.ExpectedGeneration, "qualified_observation_id", retirement.QualifiedObservationID,
		"remote_state", observation.State, "outcome", retirement.Outcome)
	return reply, nil
}

func consumeRecoveryGrant(ctx context.Context, tx *ledger.WriteTx, operationID string, receiptJSON json.RawMessage) error {
	var receipt seam.Receipt
	if err := json.Unmarshal(receiptJSON, &receipt); err != nil {
		return err
	}
	if receipt.Continuation == nil || receipt.Continuation.RecoveryEventID == "" {
		return nil
	}
	result, err := tx.Exec(ctx, `UPDATE provider_recovery_grants SET state='consumed', consumed_by=? WHERE event_id=? AND state='pending'`, operationID, string(receipt.Continuation.RecoveryEventID))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("native recovery grant changed before commit")
	}
	return nil
}
