package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Adoption is one local commit under a NEW operation/command. The original
// failed/uncertain operation stays as it was. The message owner decided the
// adoption before calling (recoverypolicy.ClassifyAdoption, the preview digest,
// the accepted head, the attempt still pending, with the conversation reserved
// against sends); this writes it.
func (s *Store) AdoptCompletedAttempt(ctx context.Context, adoption seam.RecoveryAdoptionCommit) (seam.RecoveryAdoptReply, error) {
	r, snapshot, attempt := adoption.Request, adoption.Snapshot, adoption.Attempt
	reply := seam.RecoveryAdoptReply{CommandID: r.CommandID, Outcome: "held", ConversationID: r.ConversationID, Attempt: adoption.View}
	// The original request is the user half of the pair written below.
	if attempt.Command == nil {
		return reply, errors.New("conversation: adoption has no original request to save the reply under")
	}
	head, err := readHead(ctx, string(r.ConversationID))
	if err != nil {
		return reply, err
	}
	reply.HeadID, reply.Generation = seam.OpaqueID(head.HeadID), int(head.Generation)
	userJSON, err := encodeContent(&attempt.Command.Input)
	if err != nil {
		return reply, err
	}
	responseJSON, err := encodeContent(snapshot.Recovered.Response)
	if err != nil {
		return reply, err
	}
	receiptJSON, err := json.Marshal(adoption.Receipt)
	if err != nil {
		return reply, err
	}
	terminal := seam.Result{Envelope: adoption.Receipt.Envelope, StandingAgentID: attempt.Command.StandingAgentID,
		ConversationID: r.ConversationID, MessageID: attempt.Command.MessageID, MessageGeneration: attempt.Command.MessageGeneration,
		Outcome: seam.OutcomeCompleted, Response: snapshot.Recovered.Response, ReceiptID: adoption.Receipt.ReceiptID,
		ActualBinding: adoption.Receipt.ActualBinding, ActualRouteModel: adoption.Receipt.ActualRouteModel,
		ConversationHeadID: seam.OpaqueID(head.HeadID), ConversationGeneration: int(head.Generation)}
	terminal.SchemaVersion = seam.SchemaResult
	terminal.Causal.CommandID = r.CommandID
	resultJSON, err := json.Marshal(terminal)
	if err != nil {
		return reply, err
	}
	committed, err := commitCompleted(ctx, CommitRequest{ConversationID: head.ConversationID,
		OperationID: string(adoption.Receipt.OperationID), CommandID: string(r.CommandID), ExpectedGeneration: head.Generation,
		UserMessage:      Message{MessageID: string(attempt.Command.MessageID), Content: userJSON},
		AssistantMessage: Message{MessageID: string(seam.NewOpaqueID()), Content: responseJSON}, Receipt: receiptJSON, Result: resultJSON,
		ReceiptID: string(adoption.Receipt.ReceiptID), ConfigRevision: revisionValue(adoption.Receipt.ConfigRevision)})
	if err != nil {
		return reply, err
	}
	if err = s.SetProviderAttemptState(r.AttemptOperationID, "recovered_completed"); err != nil {
		return reply, err
	}
	if err := settleDispatchIntent(ctx, string(r.AttemptOperationID), "recovered_completed"); err != nil {
		return reply, err
	}
	reply.RecoveryEventID, reply.RecoveryOperationID, reply.ReceiptID = adoption.EventID, adoption.Receipt.OperationID, adoption.Receipt.ReceiptID
	reply.Outcome, reply.HeadID, reply.Generation = "adopted_completed", seam.OpaqueID(committed.NewHead.HeadID), int(committed.NewHead.Generation)
	reply.Attempt.AvailableActions = []seam.RecoveryAction{}
	reply.Attempt.LocalOutcome = "recovered_completed"
	reply.Attempt.Message = "Recovered reply saved with the original request. No new provider turn was sent."
	body, err := json.Marshal(reply)
	if err != nil {
		return reply, err
	}
	evidence, err := json.Marshal(map[string]any{"request": r, "snapshot_id": snapshot.SnapshotID, "digest": snapshot.Digest, "observation": snapshot.Recovered.Observation, "adoption_operation_id": adoption.Receipt.OperationID, "receipt_id": adoption.Receipt.ReceiptID})
	if err != nil {
		return reply, err
	}
	f := s.flight()
	f.mu.Lock()
	f.events = append(f.events, &recoveryEvent{ID: reply.RecoveryEventID, Operation: r.AttemptOperationID, Conversation: seam.OpaqueID(head.ConversationID), Head: seam.OpaqueID(head.HeadID),
		Generation: int(head.Generation), Kind: "adopt_completed", Observation: string(evidence), CreatedAt: time.Now().UTC(), ActionCommand: r.CommandID, Result: string(body)})
	f.mu.Unlock()
	s.log.Info("conversation: completed reply adopted", "module", "conversation", "operation_id", adoption.Receipt.OperationID, "source_operation_id", r.AttemptOperationID, "receipt_id", reply.ReceiptID, "recovery_event_id", reply.RecoveryEventID, "old_head", head.HeadID, "new_head", reply.HeadID, "generation", reply.Generation)
	return reply, nil
}
