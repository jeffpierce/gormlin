package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Adoption is one local commit under a NEW operation/command. The original
// failed/uncertain operation stays as it was.
func (s *Store) AdoptCompletedAttempt(ctx context.Context, adoption seam.RecoveryAdoptionCommit) (seam.RecoveryAdoptReply, error) {
	r, snapshot, attempt := adoption.Request, adoption.Snapshot, adoption.Attempt
	reply := seam.RecoveryAdoptReply{CommandID: r.CommandID, Outcome: "held", ConversationID: r.ConversationID, Attempt: adoption.View}
	if attempt.Command == nil || attempt.Authority == nil || !snapshot.Recovered.Complete || snapshot.Recovered.Response == nil {
		return reply, errors.New("adoption requires original input and complete response")
	}
	observed := snapshot.Recovered.Observation
	if !observed.Qualified || observed.State != "completed" || observed.CompletedAt == nil || *observed.CompletedAt <= 0 {
		return reply, errors.New("adoption requires explicit provider completion metadata")
	}
	if adoption.EventID == "" || adoption.Receipt.OperationID == "" || adoption.Receipt.OperationID == attempt.OperationID || r.CommandID == attempt.Command.CommandID || adoption.Receipt.CommandID != r.CommandID {
		return reply, errors.New("adoption requires distinct local operation and command identity")
	}
	head, err := readHead(ctx, string(r.ConversationID))
	if err != nil {
		return reply, err
	}
	reply.HeadID, reply.Generation = seam.OpaqueID(head.HeadID), int(head.Generation)
	if head.HeadID != string(r.ExpectedHeadID) || head.HeadID != string(attempt.AcceptedHead) || head.Generation != int64(r.ExpectedGeneration) || head.Generation != int64(attempt.Command.ExpectedConversationGeneration) {
		return reply, errors.New("adoption requires the original accepted conversation head")
	}
	f := s.flight()
	f.mu.Lock()
	preview, havePreview := f.previews[r.SnapshotID]
	recorded := f.attempts[r.AttemptOperationID]
	valid := havePreview && recorded != nil && recorded.State == "pending" && preview.AttemptOperationID == r.AttemptOperationID &&
		string(preview.ConversationID) == head.ConversationID && string(preview.HeadID) == head.HeadID && preview.Generation == int(head.Generation) &&
		preview.ObservationID == r.ObservationID
	f.mu.Unlock()
	if !valid {
		return reply, errors.New("adoption snapshot is stale or attempt is already resolved")
	}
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
		RecoverySourceOperationID: string(r.AttemptOperationID),
		OperationID:               string(adoption.Receipt.OperationID), CommandID: string(r.CommandID), ExpectedGeneration: head.Generation,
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
	f.mu.Lock()
	f.events = append(f.events, &recoveryEvent{ID: reply.RecoveryEventID, Operation: r.AttemptOperationID, Conversation: seam.OpaqueID(head.ConversationID), Head: seam.OpaqueID(head.HeadID),
		Generation: int(head.Generation), Kind: "adopt_completed", Observation: string(evidence), CreatedAt: time.Now().UTC(), ActionCommand: r.CommandID, Result: string(body)})
	f.mu.Unlock()
	s.log.Info("conversation: completed reply adopted", "module", "conversation", "operation_id", adoption.Receipt.OperationID, "source_operation_id", r.AttemptOperationID, "receipt_id", reply.ReceiptID, "recovery_event_id", reply.RecoveryEventID, "old_head", head.HeadID, "new_head", reply.HeadID, "generation", reply.Generation)
	return reply, nil
}
