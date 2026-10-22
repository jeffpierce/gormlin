package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/recoveryevidence"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func resolveRecoveredCompletionTx(ctx context.Context, q catalogReader, producer *WorkProducer, evidence childOriginEvidence, out *seam.ChildResultObservation) error {
	stored, err := readChildSourceInvocationTx(ctx, q, producer, evidence, out.Source)
	if err != nil {
		return err
	}
	var eventJSON, created, resultJSON, actionCommand string
	var eventConversation, eventHead string
	var eventGeneration int
	err = q.QueryRow(ctx, `SELECT conversation_id,head_id,generation,observation_json,created_at,action_command_id,result_json
 FROM provider_recovery_events WHERE event_id=? AND operation_id=? AND event_kind='adopt_completed'`, string(out.Source.RecoveryEventID), string(out.Source.OperationID)).
		Scan(&eventConversation, &eventHead, &eventGeneration, &eventJSON, &created, &actionCommand, &resultJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return conversationMissing("child_result_recovery_event_missing")
	}
	if err != nil {
		return err
	}
	if eventConversation != string(acceptedInvocationTarget(stored.Invocation).ConversationID) || len(eventJSON) > maxJournalPayload || len(resultJSON) > maxJournalPayload {
		return admissionProtocol("child_result_recovery_event", "The recovery event is outside the child result bounds or scope.")
	}
	if acceptedInvocationTarget(stored.Invocation).HeadID != seam.OpaqueID(eventHead) || acceptedInvocationTarget(stored.Invocation).Generation != eventGeneration {
		return admissionProtocol("child_result_recovery_head", "The recovery event does not name the original accepted child head.")
	}
	var metadata struct {
		Request             seam.RecoveryAdoptRequest `json:"request"`
		SnapshotID          seam.OpaqueID             `json:"snapshot_id"`
		Digest              string                    `json:"digest"`
		Observation         seam.RecoveryObservation  `json:"observation"`
		AdoptionOperationID seam.OpaqueID             `json:"adoption_operation_id"`
		ReceiptID           seam.OpaqueID             `json:"receipt_id"`
	}
	if err = json.Unmarshal([]byte(eventJSON), &metadata); err != nil || metadata.Request.SnapshotID != metadata.SnapshotID || metadata.Request.AttemptOperationID != out.Source.OperationID || metadata.Request.ConversationID != acceptedInvocationTarget(stored.Invocation).ConversationID || metadata.Request.ExpectedHeadID != seam.OpaqueID(eventHead) || metadata.Request.ExpectedGeneration != eventGeneration || metadata.Request.CommandID != seam.OpaqueID(actionCommand) || metadata.ReceiptID != out.Source.ReceiptID || metadata.AdoptionOperationID == "" || metadata.AdoptionOperationID == out.Source.OperationID || metadata.Request.ObservationID == "" {
		return admissionProtocol("child_result_recovery_evidence", "The recovery evidence does not match its source coordinates.")
	}
	var reply seam.RecoveryAdoptReply
	if err = json.Unmarshal([]byte(resultJSON), &reply); err != nil || reply.CommandID != seam.OpaqueID(actionCommand) || reply.Outcome != "adopted_completed" || reply.RecoveryEventID != out.Source.RecoveryEventID || reply.RecoveryOperationID != metadata.AdoptionOperationID || reply.ReceiptID != out.Source.ReceiptID || reply.ConversationID != acceptedInvocationTarget(stored.Invocation).ConversationID || reply.HeadID == "" || reply.Generation != eventGeneration+1 {
		return admissionProtocol("child_result_recovery_reply", "The recovery adoption receipt is incomplete or inconsistent.")
	}
	var snapshotJSON, snapshotOperation, snapshotConversation, snapshotHead, snapshotDigest string
	var snapshotGeneration int
	var snapshotObservation seam.OpaqueID
	err = q.QueryRow(ctx, `SELECT operation_id,conversation_id,head_id,generation,observation_id,digest,payload_json
 FROM provider_recovery_previews WHERE snapshot_id=?`, string(metadata.SnapshotID)).Scan(&snapshotOperation, &snapshotConversation, &snapshotHead, &snapshotGeneration, &snapshotObservation, &snapshotDigest, &snapshotJSON)
	if err != nil {
		return err
	}
	if len(snapshotJSON) > maxJournalPayload {
		return admissionProtocol("child_result_recovery_snapshot_bounds", "The recovery snapshot exceeds its read bound.")
	}
	var snapshot seam.RecoveryPreviewSnapshot
	if err = json.Unmarshal([]byte(snapshotJSON), &snapshot); err != nil || snapshot.SnapshotID != metadata.SnapshotID || snapshotOperation != string(out.Source.OperationID) || snapshotConversation != string(acceptedInvocationTarget(stored.Invocation).ConversationID) || snapshotHead != eventHead || snapshotGeneration != eventGeneration || snapshotObservation != metadata.Request.ObservationID || snapshotDigest != metadata.Digest || snapshot.AttemptOperationID != out.Source.OperationID || snapshot.ConversationID != acceptedInvocationTarget(stored.Invocation).ConversationID || snapshot.HeadID != seam.OpaqueID(eventHead) || snapshot.Generation != eventGeneration || snapshot.Digest != metadata.Digest || snapshot.ObservationID != metadata.Request.ObservationID || !reflect.DeepEqual(metadata.Observation, snapshot.Recovered.Observation) || !snapshot.Recovered.Complete || snapshot.Recovered.Response == nil || !snapshot.Recovered.Observation.Qualified || snapshot.Recovered.Observation.State != "completed" || snapshot.Recovered.Observation.CompletedAt == nil || *snapshot.Recovered.Observation.CompletedAt <= 0 {
		return admissionProtocol("child_result_recovery_snapshot", "The recovery snapshot is not a qualified completed observation.")
	}
	actualDigest, err := recoveryevidence.Digest(snapshot.Recovered)
	if err != nil || actualDigest != metadata.Digest {
		return admissionProtocol("child_result_recovery_digest", "The recovery snapshot digest does not match its retained evidence.")
	}
	var receiptJSON, state string
	if err = q.QueryRow(ctx, `SELECT r.receipt_json,o.state FROM receipts r JOIN operations o ON o.operation_id=r.operation_id
 WHERE r.receipt_id=? AND r.operation_id=? AND o.command_id=? AND o.conversation_id=?`, string(out.Source.ReceiptID), string(metadata.AdoptionOperationID), string(reply.CommandID), string(acceptedInvocationTarget(stored.Invocation).ConversationID)).Scan(&receiptJSON, &state); err != nil {
		return err
	}
	if len(receiptJSON) > maxJournalPayload {
		return admissionProtocol("child_result_recovery_receipt_bounds", "The recovery receipt exceeds its read bound.")
	}
	var receipt seam.Receipt
	if err = json.Unmarshal([]byte(receiptJSON), &receipt); err != nil || receipt.SchemaVersion != seam.SchemaReceipt || state != string(seam.OutcomeCompleted) || receipt.OperationID != metadata.AdoptionOperationID || receipt.ReceiptID != out.Source.ReceiptID || receipt.CommandID != reply.CommandID || receipt.Outcome != seam.OutcomeCompleted || receipt.Causal.ConversationID != acceptedInvocationTarget(stored.Invocation).ConversationID || receipt.Causal.ParentOperationID == nil || *receipt.Causal.ParentOperationID != out.Source.OperationID || receipt.Recovery == nil || receipt.Recovery.EventID != out.Source.RecoveryEventID || receipt.Recovery.SourceOperationID != out.Source.OperationID || receipt.Recovery.SourceCommandID != stored.Invocation.Command.CommandID || receipt.Recovery.SnapshotID != metadata.SnapshotID || receipt.Recovery.Digest != metadata.Digest {
		return admissionProtocol("child_result_recovery_receipt", "The recovery receipt is not the qualified adoption receipt.")
	}
	if receipt.Recovery.SourceReceiptID != "" {
		if receipt.Recovery.SourceReceiptID != stored.Invocation.Accepted.ReceiptID {
			return admissionProtocol("child_result_recovery_source_receipt", "The recovery source receipt differs from the original accepted invocation.")
		}
		var sourceReceipt string
		if err = q.QueryRow(ctx, "SELECT receipt_id FROM receipts WHERE operation_id=? AND receipt_id=?", string(out.Source.OperationID), string(receipt.Recovery.SourceReceiptID)).Scan(&sourceReceipt); err != nil {
			return err
		}
	}
	var attemptState string
	if err = q.QueryRow(ctx, "SELECT state FROM provider_attempts WHERE operation_id=? AND conversation_id=?", string(out.Source.OperationID), string(acceptedInvocationTarget(stored.Invocation).ConversationID)).Scan(&attemptState); err != nil {
		return err
	}
	if attemptState != "recovered_completed" {
		return admissionProtocol("child_result_recovery_attempt", "The original provider attempt is not durably adopted.")
	}
	var headMessage, messageJSON string
	if err = q.QueryRow(ctx, "SELECT message_id FROM conversation_heads WHERE conversation_id=? AND head_id=? AND generation=?", string(acceptedInvocationTarget(stored.Invocation).ConversationID), string(reply.HeadID), reply.Generation).Scan(&headMessage); err != nil {
		return err
	}
	var operationMessage string
	if err = q.QueryRow(ctx, "SELECT message_id FROM operations WHERE operation_id=? AND command_id=? AND conversation_id=? AND state='completed'", string(metadata.AdoptionOperationID), string(reply.CommandID), string(acceptedInvocationTarget(stored.Invocation).ConversationID)).Scan(&operationMessage); err != nil {
		return err
	}
	if operationMessage != headMessage {
		return admissionProtocol("child_result_recovery_operation_message", "The adoption operation does not own the adopted head message.")
	}
	if err = q.QueryRow(ctx, "SELECT content_json FROM messages WHERE message_id=? AND conversation_id=? AND generation=? AND role='assistant'", headMessage, string(acceptedInvocationTarget(stored.Invocation).ConversationID), reply.Generation).Scan(&messageJSON); err != nil {
		return err
	}
	if producer.store != nil && producer.store.transcriptFiles != nil {
		ref, refErr := readTranscriptRef(ctx, q, string(acceptedInvocationTarget(stored.Invocation).ConversationID), "message", headMessage)
		if refErr != nil {
			return admissionProtocol("child_result_recovery_transcript_ref", "The adopted assistant transcript reference is unavailable.")
		}
		body, refErr := producer.store.transcriptFiles.ReadEntry(ctx, string(acceptedInvocationTarget(stored.Invocation).ConversationID), ref)
		if refErr != nil {
			return admissionProtocol("child_result_recovery_transcript_body", "The adopted assistant transcript body is unavailable.")
		}
		messageJSON = string(body)
	}
	if len(messageJSON) > maxJournalPayload {
		return admissionProtocol("child_result_recovery_message_bounds", "The adopted assistant message exceeds its read bound.")
	}
	var response seam.Content
	if err = json.Unmarshal([]byte(messageJSON), &response); err != nil || !reflect.DeepEqual(response, *snapshot.Recovered.Response) {
		return admissionProtocol("child_result_recovery_message", "The adopted assistant message does not match the qualified recovery response.")
	}
	out.InvocationID, out.OriginalOperationID = stored.Invocation.InvocationID, out.Source.OperationID
	out.Outcome, out.Response = seam.OutcomeCompleted, snapshot.Recovered.Response
	out.SourceObservedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil || out.SourceObservedAt.IsZero() {
		return admissionProtocol("child_result_recovery_timestamp", "The recovery event timestamp is invalid.")
	}
	return nil
}
