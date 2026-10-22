package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func readChildStopTx(ctx context.Context, q catalogReader, producer *WorkProducer, origin seam.OpaqueID) (*seam.ChildStopReceipt, error) {
	if producer == nil || producer.store == nil {
		return nil, producerUnavailable("producer_capability_invalid")
	}
	if !boundedIdentity(string(origin), 512) {
		return nil, admissionProtocol("child_stop_origin", "The child stop origin identity is invalid.")
	}
	if err := producer.validFor(producer.store); err != nil {
		return nil, err
	}
	return readChildStopForIdentityTx(ctx, q, producer.identity, origin)
}

func readChildStopForIdentityTx(ctx context.Context, q catalogReader, identity seam.WorkProducerIdentity, origin seam.OpaqueID) (*seam.ChildStopReceipt, error) {
	if !validProducerIdentity(identity) || !boundedIdentity(string(origin), 512) {
		return nil, admissionProtocol("child_stop_origin", "The child stop origin identity is invalid.")
	}
	evidence, err := childOriginEvidenceForIdentityTx(ctx, q, identity, origin)
	if err != nil {
		return nil, err
	}
	key, err := producerKey(identity)
	if err != nil {
		return nil, err
	}
	var stopID, operationID, receiptID, commandID, digest, request, receiptJSON, created string
	var revision int64
	err = q.QueryRow(ctx, `SELECT stop_id,operation_id,receipt_id,command_id,producer_revision,
  request_digest,request_json,receipt_json,created_at
  FROM child_stop_intents WHERE child_work_origin_id=? AND producer_key=?`, string(origin), key).Scan(
		&stopID, &operationID, &receiptID, &commandID, &revision, &digest, &request, &receiptJSON, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(request) > maxJournalPayload || len(receiptJSON) > maxJournalPayload {
		return nil, admissionProtocol("child_stop_bounds", "The saved child stop exceeds its read bound.")
	}
	var wrapper childStopRequest
	if json.Unmarshal([]byte(request), &wrapper) != nil || wrapper.Action != childStopAction {
		return nil, admissionProtocol("child_stop_corrupt", "The saved child stop command is invalid.")
	}
	canonical, err := json.Marshal(wrapper)
	if err != nil || string(canonical) != request {
		return nil, admissionProtocol("child_stop_corrupt", "The saved child stop command is not canonical.")
	}
	actual, body, err := childStopDigest(wrapper.Command)
	if err != nil || actual != digest || string(body) != request ||
		!boundedIdentity(stopID, 512) || !boundedIdentity(operationID, 512) ||
		!boundedIdentity(receiptID, 512) || !boundedIdentity(commandID, 512) ||
		!boundedIdentity(digest, 128) || wrapper.Command.CommandID != seam.OpaqueID(commandID) ||
		wrapper.Command.ChildWorkOriginID != origin ||
		wrapper.Command.ProducerRevision != revision {
		return nil, admissionProtocol("child_stop_identity", "The saved child stop command identity is inconsistent.")
	}
	var receipt seam.ChildStopReceipt
	if json.Unmarshal([]byte(receiptJSON), &receipt) != nil || string(receiptJSON) == "" ||
		receipt.SchemaVersion != seam.ChildStopSchema || receipt.StopID != seam.OpaqueID(stopID) ||
		receipt.OperationID != seam.OpaqueID(operationID) || receipt.ReceiptID != seam.OpaqueID(receiptID) ||
		receipt.Command != wrapper.Command || receipt.Command.ProducerRevision != evidence.Receipt.ProducerRevision ||
		receipt.Producer != identity ||
		receipt.Child != evidence.Receipt.Child || receipt.Parent != evidence.Receipt.Destination ||
		receipt.Outcome != seam.OutcomeCancelled || receipt.RequestDigest != digest {
		return nil, admissionProtocol("child_stop_association", "The saved child stop receipt is inconsistent.")
	}
	canonicalReceipt, err := json.Marshal(receipt)
	if err != nil || string(canonicalReceipt) != receiptJSON {
		return nil, admissionProtocol("child_stop_corrupt", "The saved child stop receipt is not canonical.")
	}
	stamp, err := time.Parse(time.RFC3339Nano, created)
	if err != nil || stamp.IsZero() || !receipt.CreatedAt.Equal(stamp) {
		return nil, admissionProtocol("child_stop_created_at", "The saved child stop time is invalid.")
	}
	_, invocationErr := readWorkInvocationTx(ctx, q, key, origin)
	if invocationErr == nil {
		return nil, admissionProtocol("child_stop_invocation_present", "A stopped child already has an accepted invocation.")
	}
	if !isWorkInvocationMissing(invocationErr) {
		return nil, invocationErr
	}
	raw, err := json.Marshal(receipt)
	if err != nil || len(raw) > maxJournalPayload {
		return nil, admissionProtocol("child_stop_bounds", "The child stop receipt exceeds its read bound.")
	}
	if !reflect.DeepEqual(receipt.Child, evidence.Receipt.Child) || !reflect.DeepEqual(receipt.Parent, evidence.Receipt.Destination) {
		return nil, admissionProtocol("child_stop_scope", "The child stop receipt is outside its saved child scope.")
	}
	return &receipt, nil
}
