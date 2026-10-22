package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const wakeStopAction = "wake-stop"

type wakeStopRequest struct {
	Action  string               `json:"action"`
	Command seam.WakeStopCommand `json:"command"`
}

func wakeStopDigest(command seam.WakeStopCommand) (string, []byte, error) {
	if !boundedIdentity(string(command.CommandID), 512) || !boundedIdentity(string(command.WakeWorkOriginID), 512) || command.ProducerRevision <= 0 {
		return "", nil, admissionProtocol("wake_stop_shape", "The wake stop command is invalid.")
	}
	body, err := json.Marshal(wakeStopRequest{Action: wakeStopAction, Command: command})
	if err != nil || len(body) > seam.MaxWorkCommandBytes {
		return "", nil, admissionProtocol("wake_stop_bounds", "The wake stop command exceeds its bound.")
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), body, nil
}

func readWakeStopTx(ctx context.Context, q catalogReader, producer *WorkProducer, origin seam.OpaqueID) (*seam.WakeStopReceipt, error) {
	if producer == nil || producer.store == nil {
		return nil, producerUnavailable("producer_capability_invalid")
	}
	if !boundedIdentity(string(origin), 512) {
		return nil, admissionProtocol("wake_stop_origin", "The wake stop origin identity is invalid.")
	}
	if err := producer.validFor(producer.store); err != nil {
		return nil, err
	}
	originView, err := (&WorkDispatch{store: producer.store, producer: producer, command: seam.WorkDispatchCommand{WorkOriginID: origin}}).loadOrigin(ctx, q)
	if err != nil {
		return nil, err
	}
	if originView.kind != "wake" {
		return nil, conversationMissing("wake_stop_origin_kind_mismatch")
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return nil, err
	}
	var stopID, operationID, receiptID, commandID, digest, request, receiptJSON, created string
	var revision int64
	err = q.QueryRow(ctx, `SELECT stop_id,operation_id,receipt_id,command_id,producer_revision,request_digest,request_json,receipt_json,created_at
 FROM wake_stop_intents WHERE wake_work_origin_id=? AND producer_key=?`, string(origin), key).Scan(
		&stopID, &operationID, &receiptID, &commandID, &revision, &digest, &request, &receiptJSON, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(request) > maxJournalPayload || len(receiptJSON) > maxJournalPayload {
		return nil, admissionProtocol("wake_stop_bounds", "The saved wake stop exceeds its read bound.")
	}
	var wrapper wakeStopRequest
	if json.Unmarshal([]byte(request), &wrapper) != nil || wrapper.Action != wakeStopAction {
		return nil, admissionProtocol("wake_stop_corrupt", "The saved wake stop command is invalid.")
	}
	canonical, body, actualErr := wakeStopDigest(wrapper.Command)
	if actualErr != nil || canonical != digest || string(body) != request ||
		!boundedIdentity(stopID, 512) || !boundedIdentity(operationID, 512) || !boundedIdentity(receiptID, 512) ||
		!boundedIdentity(commandID, 512) || !boundedIdentity(digest, 128) || wrapper.Command.CommandID != seam.OpaqueID(commandID) ||
		wrapper.Command.WakeWorkOriginID != origin || wrapper.Command.ProducerRevision != revision {
		return nil, admissionProtocol("wake_stop_identity", "The saved wake stop command identity is inconsistent.")
	}
	var receipt seam.WakeStopReceipt
	if json.Unmarshal([]byte(receiptJSON), &receipt) != nil || receipt.SchemaVersion != seam.WakeStopSchema ||
		receipt.StopID != seam.OpaqueID(stopID) || receipt.OperationID != seam.OpaqueID(operationID) || receipt.ReceiptID != seam.OpaqueID(receiptID) ||
		receipt.Command != wrapper.Command || receipt.Producer != producer.identity || receipt.Destination != originView.target ||
		receipt.Outcome != seam.OutcomeCancelled || receipt.RequestDigest != digest {
		return nil, admissionProtocol("wake_stop_association", "The saved wake stop receipt is inconsistent.")
	}
	canonicalReceipt, err := json.Marshal(receipt)
	if err != nil || string(canonicalReceipt) != receiptJSON {
		return nil, admissionProtocol("wake_stop_corrupt", "The saved wake stop receipt is not canonical.")
	}
	stamp, err := time.Parse(time.RFC3339Nano, created)
	if err != nil || stamp.IsZero() || !receipt.CreatedAt.Equal(stamp) {
		return nil, admissionProtocol("wake_stop_created_at", "The saved wake stop time is invalid.")
	}

	state, operation, err := pendingWakeStateTx(ctx, q, producer, origin, originView.target)
	if err != nil {
		return nil, err
	}
	if state != "removed" || operation != "" {
		return nil, admissionProtocol("wake_stop_pending_state", "The saved withdrawal does not match its removed inbox item.")
	}

	return &receipt, nil
}

func checkWakeStopCommandCollision(ctx context.Context, q catalogReader, commandID seam.OpaqueID) error {
	queries := []string{
		"SELECT command_id FROM wake_stop_intents WHERE command_id=?",
		"SELECT command_id FROM child_stop_intents WHERE command_id=?",
		"SELECT command_id FROM work_execution_plans WHERE command_id=?",
		"SELECT command_id FROM child_result_deliveries WHERE command_id=?",
		"SELECT command_id FROM operations WHERE command_id=?",
		"SELECT command_id FROM dispatch_intents WHERE command_id=?",
		"SELECT command_id FROM conversation_actions WHERE command_id=?",
	}
	for _, query := range queries {
		var found string
		err := q.QueryRow(ctx, query, string(commandID)).Scan(&found)
		if err == nil {
			return admissionConflict("wake_stop_command_collision", "The wake stop command identity is already used.")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

func pendingWakeStateTx(ctx context.Context, q catalogReader, producer *WorkProducer, origin seam.OpaqueID, target seam.ConversationCoordinate) (string, string, error) {
	key, err := producerKey(producer.identity)
	if err != nil {
		return "", "", err
	}
	var state, providerOperation string
	err = q.QueryRow(ctx, `SELECT i.state,i.operation_id FROM conversation_inbox i JOIN work_origins w ON w.work_origin_id=i.item_id
 WHERE i.item_id=? AND w.producer_key=? AND w.destination_standing_agent_id=? AND i.conversation_id=?`, string(origin), key, string(target.StandingAgentID), string(target.ConversationID)).Scan(&state, &providerOperation)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", conversationMissing("wake_pending_missing")
	}
	return state, providerOperation, err
}

// StopWakeTx performs the stop/read/admission race inside the caller-owned
// writer. It does not commit, so heartbeat resolution can link its own receipt.
func (s *Store) StopWakeTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, command seam.WakeStopCommand) (out seam.WakeStopReply, err error) {
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return out, admissionProtocol("transaction_owner", "The wake stop transaction does not belong to this store.")
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	digest, request, err := wakeStopDigest(command)
	if err != nil {
		return out, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, err
	}
	saved, err := readWakeStopTx(ctx, tx, producer, command.WakeWorkOriginID)
	if err != nil {
		return out, err
	}
	if saved != nil {
		if saved.RequestDigest != digest || !reflect.DeepEqual(saved.Command, command) {
			return out, admissionConflict("wake_stop_changed", "This wake origin already has a different stop request.")
		}
		return seam.WakeStopReply{Disposition: "stopped", Stop: saved, Replayed: true}, nil
	}
	originView, err := (&WorkDispatch{store: s, producer: producer, command: seam.WorkDispatchCommand{WorkOriginID: command.WakeWorkOriginID}}).loadOrigin(ctx, tx)
	if err != nil {
		return out, err
	}
	if originView.kind != "wake" {
		return out, conversationMissing("wake_stop_origin_kind_mismatch")
	}
	var originRevision int64
	if err = tx.QueryRow(ctx, "SELECT producer_revision FROM work_origins WHERE work_origin_id=? AND producer_key=?", string(command.WakeWorkOriginID), key).Scan(&originRevision); err != nil {
		return out, err
	}
	if originRevision != command.ProducerRevision {
		return out, admissionConflict("wake_stop_producer_revision", "The wake stop does not name the original producer revision.")
	}
	if err = qualifyChildStopProducer(ctx, tx, producer, command.ProducerRevision); err != nil {
		return out, err
	}

	state, providerOperation, err := pendingWakeStateTx(ctx, tx, producer, command.WakeWorkOriginID, originView.target)
	if err != nil {
		return out, err
	}
	var cause string
	if err = tx.QueryRow(ctx, "SELECT cause FROM conversation_inbox WHERE item_id=?", command.WakeWorkOriginID).Scan(&cause); err != nil {
		return out, err
	}
	if (state != "pending" && state != "failed" && state != "removed") || providerOperation != "" || cause == "provider_handoff_uncertain" {
		return seam.WakeStopReply{Disposition: "already_admitted"}, nil
	}
	if err = checkWakeStopCommandCollision(ctx, tx, command.CommandID); err != nil {
		return out, err
	}
	now := time.Now().UTC()
	receipt := seam.WakeStopReceipt{SchemaVersion: seam.WakeStopSchema, StopID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Command: command, Producer: producer.identity, Destination: originView.target, Outcome: seam.OutcomeCancelled, RequestDigest: digest, CreatedAt: now}
	receiptJSON, err := json.Marshal(receipt)
	if err != nil || len(receiptJSON) > maxJournalPayload {
		return out, admissionProtocol("wake_stop_bounds", "The wake stop receipt exceeds its bound.")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wake_stop_intents(stop_id,operation_id,receipt_id,wake_work_origin_id,producer_key,command_id,producer_revision,request_digest,request_json,receipt_json,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, string(receipt.StopID), string(receipt.OperationID), string(receipt.ReceiptID), string(command.WakeWorkOriginID), key, string(command.CommandID), command.ProducerRevision, digest, string(request), string(receiptJSON), now.Format(time.RFC3339Nano)); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `UPDATE conversation_inbox SET state='removed',cause='source_withdrawn',revision=revision+1 WHERE item_id=? AND state IN ('pending','failed','removed')`, command.WakeWorkOriginID); err != nil {
		return out, err
	}
	return seam.WakeStopReply{Disposition: "stopped", Stop: &receipt}, nil
}

// StopWake opens and owns the writer for a standalone operator withdrawal.
func (s *Store) StopWake(ctx context.Context, producer *WorkProducer, command seam.WakeStopCommand) (out seam.WakeStopReply, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out, err = s.StopWakeTx(ctx, tx, producer, command)
	if err != nil {
		return out, err
	}
	if out.Disposition != "stopped" || out.Replayed {
		return out, nil
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Store) ReadWakeStop(ctx context.Context, producer *WorkProducer, origin seam.OpaqueID) (*seam.WakeStopReceipt, error) {
	if err := producer.validFor(s); err != nil {
		return nil, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	return readWakeStopTx(ctx, tx, producer, origin)
}
