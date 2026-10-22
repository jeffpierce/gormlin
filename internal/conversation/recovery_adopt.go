package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

// Adoption is one local commit under a NEW operation/command. The original
// failed/uncertain operation and all its receipts remain immutable evidence.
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
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return reply, err
	}
	defer tx.Rollback()
	head, err := readHead(ctx, tx, string(r.ConversationID))
	if err != nil {
		return reply, err
	}
	reply.HeadID, reply.Generation = seam.OpaqueID(head.HeadID), int(head.Generation)
	if head.HeadID != string(r.ExpectedHeadID) || head.HeadID != string(attempt.AcceptedHead) || head.Generation != int64(r.ExpectedGeneration) || head.Generation != int64(attempt.Command.ExpectedConversationGeneration) {
		return reply, errors.New("adoption requires the original accepted conversation head")
	}
	var valid int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM provider_recovery_previews p JOIN provider_attempts a ON a.operation_id=p.operation_id WHERE p.snapshot_id=? AND p.operation_id=? AND p.conversation_id=? AND p.head_id=? AND p.generation=? AND p.observation_id=? AND p.digest=? AND a.state='pending'`, string(r.SnapshotID), string(r.AttemptOperationID), head.ConversationID, head.HeadID, head.Generation, string(r.ObservationID), snapshot.Digest).Scan(&valid); err != nil {
		return reply, err
	}
	if valid != 1 {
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
	committed, err := commitCompletedTx(ctx, tx, CommitRequest{ConversationID: head.ConversationID,
		RecoverySourceOperationID: string(r.AttemptOperationID),
		OperationID:               string(adoption.Receipt.OperationID), CommandID: string(r.CommandID), ExpectedGeneration: head.Generation,
		UserMessage:      Message{MessageID: string(attempt.Command.MessageID), Content: userJSON},
		AssistantMessage: Message{MessageID: string(seam.NewOpaqueID()), Content: responseJSON}, Receipt: receiptJSON,
		ReceiptID: string(adoption.Receipt.ReceiptID), ConfigRevision: revisionValue(adoption.Receipt.ConfigRevision)})
	if err != nil {
		return reply, err
	}
	result, err := tx.Exec(ctx, `UPDATE provider_attempts SET state='recovered_completed' WHERE operation_id=? AND state='pending'`, string(r.AttemptOperationID))
	if err != nil {
		return reply, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return reply, err
	}
	if n != 1 {
		return reply, errors.New("adoption attempt changed")
	}
	if err := settleDispatchIntentTx(ctx, tx, string(r.AttemptOperationID), "recovered_completed"); err != nil {
		return reply, err
	}
	reply.RecoveryEventID, reply.RecoveryOperationID, reply.ReceiptID = adoption.EventID, adoption.Receipt.OperationID, adoption.Receipt.ReceiptID
	reply.Outcome, reply.HeadID, reply.Generation = "adopted_completed", seam.OpaqueID(committed.NewHead.HeadID), int(committed.NewHead.Generation)
	reply.Attempt.AvailableActions = []string{}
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
	_, err = tx.Exec(ctx, `INSERT INTO provider_recovery_events(event_id,operation_id,conversation_id,head_id,generation,event_kind,observation_json,created_at,action_command_id,result_json) VALUES(?,?,?,?,?,'adopt_completed',?,?,?,?)`, string(reply.RecoveryEventID), string(r.AttemptOperationID), head.ConversationID, head.HeadID, head.Generation, string(evidence), time.Now().UTC().Format(time.RFC3339Nano), string(r.CommandID), string(body))
	if err != nil {
		return reply, err
	}
	if err := tx.Commit(); err != nil {
		return reply, err
	}
	s.log.Info("conversation: completed reply adopted", "module", "conversation", "operation_id", adoption.Receipt.OperationID, "source_operation_id", r.AttemptOperationID, "receipt_id", reply.ReceiptID, "recovery_event_id", reply.RecoveryEventID, "old_head", head.HeadID, "new_head", reply.HeadID, "generation", reply.Generation)
	return reply, nil
}
