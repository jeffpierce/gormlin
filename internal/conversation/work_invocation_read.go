package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type workInvocationStored struct {
	Invocation                                         seam.WorkInvocation
	CommandJSON, AcceptedJSON, OriginJSON, OperationID string
}

func readWorkInvocationTx(ctx context.Context, q catalogReader, key string, originID seam.OpaqueID) (out workInvocationStored, err error) {
	return readInvocationTx(ctx, q, key, originID, false, "")
}

func readLatestWorkInvocationTx(ctx context.Context, q catalogReader, key string, originID seam.OpaqueID, fileStores ...*TranscriptFiles) (out workInvocationStored, err error) {
	out, err = readInvocationTx(ctx, q, key, originID, true, "")
	if err == nil {
		err = qualifyWorkInvocationChainTx(ctx, q, key, &out, fileStores...)
	}
	return out, err
}

func readExactWorkInvocationTx(ctx context.Context, q catalogReader, key string, originID, operation seam.OpaqueID, fileStores ...*TranscriptFiles) (out workInvocationStored, err error) {
	if operation == "" {
		return out, admissionProtocol("invocation_operation", "An exact work operation is required.")
	}
	out, err = readInvocationTx(ctx, q, key, originID, false, operation)
	if err == nil {
		err = qualifyWorkInvocationChainTx(ctx, q, key, &out, fileStores...)
	}
	return out, err
}

func readInvocationTx(ctx context.Context, q catalogReader, key string, originID seam.OpaqueID, latest bool, operation seam.OpaqueID) (out workInvocationStored, err error) {
	var invocation, commandID, digest, created, originOperation string
	var previousOperation, rolloverCommand string
	var active int
	var sequence int64
	var acceptedHead seam.OpaqueID
	var acceptedGeneration int
	var started, terminal sql.NullString
	query := `SELECT i.invocation_id,i.command_id,i.request_digest,i.request_json,i.created_at,i.operation_id,
	 d.accepted_json,d.state,d.active,d.origin_json,d.effect_started_at,d.terminal_at,w.operation_id,d.expected_head_id,d.expected_generation,1,'',''
 FROM work_invocations i JOIN work_origins w ON w.work_origin_id=i.work_origin_id
 JOIN dispatch_intents d ON d.operation_id=i.operation_id WHERE i.work_origin_id=? AND w.producer_key=?`
	args := []any{originID, key}
	if latest || operation != "" {
		query = `WITH all_invocations AS (
			SELECT invocation_id,work_origin_id,command_id,request_digest,request_json,operation_id,created_at,1 sequence,'' previous_operation_id,'' rollover_command_id FROM work_invocations
 UNION ALL
			SELECT invocation_id,work_origin_id,command_id,request_digest,request_json,operation_id,created_at,sequence,previous_operation_id,rollover_command_id FROM work_continuation_invocations
 ) SELECT i.invocation_id,i.command_id,i.request_digest,i.request_json,i.created_at,i.operation_id,
		 d.accepted_json,d.state,d.active,d.origin_json,d.effect_started_at,d.terminal_at,w.operation_id,d.expected_head_id,d.expected_generation,i.sequence,i.previous_operation_id,i.rollover_command_id
 FROM all_invocations i JOIN work_origins w ON w.work_origin_id=i.work_origin_id
 JOIN dispatch_intents d ON d.operation_id=i.operation_id WHERE i.work_origin_id=? AND w.producer_key=?`
	}
	if operation != "" {
		query += " AND i.operation_id=?"
		args = append(args, operation)
	}
	if latest {
		query += " ORDER BY i.sequence DESC LIMIT 1"
	}
	err = q.QueryRow(ctx, query, args...).Scan(
		&invocation, &commandID, &digest, &out.CommandJSON, &created, &out.OperationID, &out.AcceptedJSON, &out.Invocation.State, &active, &out.OriginJSON, &started, &terminal, &originOperation, &acceptedHead, &acceptedGeneration, &sequence, &previousOperation, &rolloverCommand)
	if errors.Is(err, sql.ErrNoRows) {
		return out, conversationMissing("work_invocation_missing")
	}
	if err != nil {
		return out, err
	}
	if len(out.CommandJSON) > maxJournalPayload || len(out.AcceptedJSON) > maxJournalPayload || len(out.OriginJSON) > maxJournalPayload ||
		len(out.CommandJSON)+len(out.AcceptedJSON)+len(out.OriginJSON) > 16<<20 {
		return out, admissionProtocol("invocation_bounds", "The saved invocation exceeds its read bound.")
	}
	if json.Unmarshal([]byte(out.CommandJSON), &out.Invocation.Command) != nil {
		return out, admissionProtocol("invocation_corrupt", "The saved dispatch command is invalid.")
	}
	cmd := out.Invocation.Command
	actual, err := workDispatchDigest(cmd)
	if err != nil || actual != digest || string(cmd.CommandID) != commandID || cmd.WorkOriginID != originID {
		return out, admissionProtocol("invocation_identity", "The saved invocation identity is inconsistent.")
	}
	if json.Unmarshal([]byte(out.AcceptedJSON), &out.Invocation.Accepted) != nil {
		return out, admissionProtocol("acceptance_corrupt", "The saved work acceptance is invalid.")
	}
	a := out.Invocation.Accepted
	if a.SchemaVersion != seam.SchemaAccepted || a.State != seam.AcceptanceAccepted || string(a.OperationID) != out.OperationID || a.CommandID != cmd.CommandID ||
		a.ConversationID != cmd.Target.ConversationID || a.StandingAgentID != cmd.Target.StandingAgentID || a.ConversationHeadID != acceptedHead ||
		a.ExpectedConversationGeneration != acceptedGeneration || a.ReceiptID == "" || a.MessageID == "" || a.MessageGeneration != seam.FirstMessageGeneration ||
		a.Causal.ParentOperationID == nil || string(*a.Causal.ParentOperationID) != originOperation {
		return out, admissionProtocol("acceptance_identity", "The saved acceptance does not match this invocation.")
	}
	var origin struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if json.Unmarshal([]byte(out.OriginJSON), &origin) != nil || origin.Origin == nil || origin.Origin.Kind != "work" || origin.Origin.Work == nil ||
		origin.Origin.Work.WorkOriginID != originID || string(origin.Origin.Work.InvocationID) != invocation || string(origin.Origin.Work.OriginOperationID) != originOperation ||
		origin.Origin.ConversationID != cmd.Target.ConversationID || origin.Origin.AttachmentID != "" || origin.Endpoint.EndpointID == "" || origin.Endpoint.Generation <= 0 {
		return out, admissionProtocol("origin_corrupt", "The retained work provenance is invalid.")
	}
	savedKey, e := producerKey(origin.Origin.Work.Producer)
	if e != nil || savedKey != key || origin.Endpoint.PrincipalID != origin.Origin.Work.Producer.PrincipalID {
		return out, producerUnavailable("producer_scope_mismatch")
	}
	out.Invocation.InvocationID = seam.OpaqueID(invocation)
	out.Invocation.WorkOriginID = originID
	if sequence <= 0 {
		return out, admissionProtocol("invocation_sequence", "The saved work invocation sequence is invalid.")
	}
	out.Invocation.Sequence = uint64(sequence)
	if sequence == 1 {
		if previousOperation != "" || rolloverCommand != "" || out.Invocation.Command.Sequence > 1 {
			return out, admissionProtocol("invocation_sequence", "The original work invocation carries successor coordinates.")
		}
	} else if uint64(sequence) != out.Invocation.Command.Sequence || previousOperation != string(out.Invocation.Command.PreviousOperationID) || rolloverCommand != string(out.Invocation.Command.RolloverCommandID) {
		return out, admissionProtocol("invocation_sequence", "The successor invocation metadata is inconsistent.")
	}
	out.Invocation.RequestDigest = digest
	out.Invocation.Active = active != 0
	out.Invocation.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return out, err
	}
	if started.Valid {
		t, e := time.Parse(time.RFC3339Nano, started.String)
		if e != nil {
			return out, e
		}
		out.Invocation.EffectStartedAt = &t
	}
	if terminal.Valid {
		t, e := time.Parse(time.RFC3339Nano, terminal.String)
		if e != nil {
			return out, e
		}
		out.Invocation.TerminalAt = &t
	}
	return out, nil
}
func (s *Store) ReadWorkInvocation(ctx context.Context, producer *WorkProducer, originID seam.OpaqueID) (out seam.WorkInvocation, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if !boundedIdentity(string(originID), 512) {
		return out, admissionProtocol("origin_id_shape", "The work origin identity is invalid.")
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	stored, err := readWorkInvocationTx(ctx, tx, key, originID)
	if err != nil {
		return out, err
	}
	out = stored.Invocation
	err = readOriginalWorkResultTx(ctx, tx, &stored, s.transcriptFiles)
	if err != nil {
		return out, err
	}
	if stored.Invocation.Result == nil {
		return out, nil
	}
	out = stored.Invocation
	encoded, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	if len(encoded) > 16<<20 {
		return seam.WorkInvocation{}, admissionProtocol("invocation_bounds", "The invocation exceeds its read bound.")
	}
	return out, nil
}

func readOriginalWorkResultTx(ctx context.Context, q catalogReader, stored *workInvocationStored, fileStores ...*TranscriptFiles) error {
	result, err := readAcceptedOperationResultTx(ctx, q, stored.Invocation.Accepted,
		len(stored.CommandJSON)+len(stored.AcceptedJSON)+len(stored.OriginJSON), fileStores...)
	if err == nil {
		stored.Invocation.Result = result
	}
	return err
}

func readAcceptedOperationResultTx(ctx context.Context, q catalogReader, accepted seam.Accepted, metadataBytes int, fileStores ...*TranscriptFiles) (*seam.Result, error) {
	var schema, payload string
	err := q.QueryRow(ctx, "SELECT schema_version,payload_json FROM conversation_frames WHERE operation_id=? AND event_key='result'", accepted.OperationID).Scan(&schema, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(fileStores) > 0 && fileStores[0] != nil {
		ref, refErr := readTranscriptRef(ctx, q, string(accepted.ConversationID), "result", string(accepted.OperationID))
		if refErr != nil {
			return nil, fmt.Errorf("load canonical result reference %s: %w", accepted.OperationID, refErr)
		}
		canonical, readErr := fileStores[0].ReadEntry(ctx, string(accepted.ConversationID), ref)
		if readErr != nil {
			return nil, fmt.Errorf("load canonical result body %s: %w", accepted.OperationID, readErr)
		}
		payload = string(canonical)
	} else {
		if err := requireFileRefManagerWhenReferenced(ctx, q, string(accepted.ConversationID), "result", string(accepted.OperationID), nil); err != nil {
			return nil, err
		}
	}
	if len(payload) > maxJournalPayload || len(payload)+metadataBytes > 16<<20 {
		return nil, admissionProtocol("result_bounds", "The invocation result exceeds its read bound.")
	}
	var result seam.Result
	if schema != seam.SchemaResult || json.Unmarshal([]byte(payload), &result) != nil || result.SchemaVersion != seam.SchemaResult ||
		result.OperationID != accepted.OperationID || result.ConversationID != accepted.ConversationID || result.ReceiptID != accepted.ReceiptID || result.MessageID != accepted.MessageID {
		return nil, admissionProtocol("result_association", "The retained result does not belong to this invocation.")
	}
	var outcome, state, receiptJSON string
	err = q.QueryRow(ctx, `SELECT r.outcome,o.state,r.receipt_json FROM receipts r JOIN operations o ON o.operation_id=r.operation_id
 WHERE r.receipt_id=? AND r.operation_id=? AND o.command_id=? AND o.conversation_id=?`, result.ReceiptID, accepted.OperationID, accepted.CommandID, accepted.ConversationID).Scan(&outcome, &state, &receiptJSON)
	if err != nil {
		return nil, fmt.Errorf("work invocation receipt association: %w", err)
	}
	if len(receiptJSON) > maxJournalPayload {
		return nil, admissionProtocol("receipt_bounds", "The saved receipt exceeds its read bound.")
	}
	var receipt seam.Receipt
	if json.Unmarshal([]byte(receiptJSON), &receipt) != nil || receipt.ReceiptID != result.ReceiptID || receipt.OperationID != result.OperationID ||
		receipt.CommandID != accepted.CommandID || receipt.Outcome != result.Outcome || outcome != string(result.Outcome) || state != outcome {
		return nil, admissionProtocol("result_receipt", "The saved result and durable receipt disagree.")
	}
	return &result, nil
}
