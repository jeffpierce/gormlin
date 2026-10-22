package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"reflect"
	"time"
)

const childStopAction = "child-stop"

type childStopRequest struct {
	Action  string                `json:"action"`
	Command seam.ChildStopCommand `json:"command"`
}

// childStopRefusal is the one authoritative refusal for a stopped origin.
func childStopRefusal() error {
	return seam.TypedError{
		Code: seam.CodeCancelled, Phase: seam.PhaseCancellation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: "The child was stopped before provider admission.",
		UnderlyingCause: seam.UnderlyingCause{
			Source: "internal/conversation", Type: "child_stopped_before_admission",
		},
	}
}

func childStopDigest(command seam.ChildStopCommand) (string, []byte, error) {
	if !boundedIdentity(string(command.CommandID), 512) ||
		!boundedIdentity(string(command.ChildWorkOriginID), 512) ||
		command.ProducerRevision <= 0 {
		return "", nil, admissionProtocol("child_stop_shape", "The child stop command is invalid.")
	}
	body, err := json.Marshal(childStopRequest{Action: childStopAction, Command: command})
	if err != nil || len(body) > seam.MaxWorkCommandBytes {
		return "", nil, admissionProtocol("child_stop_bounds", "The child stop command exceeds its bound.")
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), body, nil
}

func checkChildStopPlanCollision(ctx context.Context, q catalogReader, commandID seam.OpaqueID) error {
	var found string
	err := q.QueryRow(ctx, "SELECT command_id FROM work_execution_plans WHERE command_id=?", string(commandID)).Scan(&found)
	if err == nil {
		return admissionConflict("child_stop_command_collision", "The child stop command identity is already used.")
	}
	if !isNoRows(err) {
		return err
	}
	return nil
}

func isNoRows(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}

func qualifyChildStopProducer(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, revision int64) error {
	if err := producer.validator(ctx, tx, producer.identity, revision); err != nil {
		return typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The work producer resource is unavailable.")
	}
	var principal seam.OpaqueID
	if err := tx.QueryRow(ctx, "SELECT principal_id FROM conversation_principals WHERE singleton=1").Scan(&principal); err != nil {
		return err
	}
	if principal != producer.identity.PrincipalID {
		return producerUnavailable("principal_mismatch")
	}
	return nil
}

// StopUnadmittedChild atomically records a pre-admission stop or returns the
// exact durable provider invocation that won the admission race.
func (s *Store) StopUnadmittedChild(ctx context.Context, producer *WorkProducer, command seam.ChildStopCommand) (out seam.ChildStopReply, err error) {
	defer func() {
		if err != nil && s != nil && s.log != nil {
			s.log.Warn("conversation.child.stop_refused", "module", "conversation",
				"child_work_origin_id", safeLogID(command.ChildWorkOriginID),
				"command_id", safeLogID(command.CommandID), "producer_revision", command.ProducerRevision,
				"code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		}
	}()
	if producer == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	digest, request, err := childStopDigest(command)
	if err != nil {
		return out, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	saved, err := readChildStopTx(ctx, tx, producer, command.ChildWorkOriginID)
	if err != nil {
		return out, err
	}
	if saved != nil {
		if saved.RequestDigest != digest || !reflect.DeepEqual(saved.Command, command) {
			return out, admissionConflict("child_stop_changed", "This child origin already has a different stop request.")
		}
		out = seam.ChildStopReply{Disposition: "stopped", Stop: saved, Replayed: true}
		s.log.Info("conversation.child.stop_replayed", "module", "conversation", "child_work_origin_id", command.ChildWorkOriginID, "stop_id", saved.StopID, "operation_id", saved.OperationID, "receipt_id", saved.ReceiptID)
		return out, nil
	}
	evidence, err := s.childOriginEvidenceTx(ctx, tx, producer, command.ChildWorkOriginID)
	if err != nil {
		return out, err
	}
	if evidence.Receipt.ProducerRevision != command.ProducerRevision {
		return out, admissionConflict("child_stop_producer_revision", "The stop command does not name the original producer revision.")
	}
	invocation, invocationErr := readWorkInvocationTx(ctx, tx, key, command.ChildWorkOriginID)
	if invocationErr == nil {
		if err = qualifyChildStopProducer(ctx, tx, producer, command.ProducerRevision); err != nil {
			return out, err
		}
		out = seam.ChildStopReply{Disposition: "already_admitted", Invocation: &invocation.Invocation}
		s.log.Info("conversation.child.stop_admission_won", "module", "conversation", "child_work_origin_id", command.ChildWorkOriginID, "invocation_id", invocation.Invocation.InvocationID, "operation_id", invocation.Invocation.Accepted.OperationID)
		return out, nil
	}
	if !isWorkInvocationMissing(invocationErr) {
		return out, invocationErr
	}
	if err = qualifyChildStopProducer(ctx, tx, producer, command.ProducerRevision); err != nil {
		return out, err
	}
	if err = checkChildResultCommandCollision(ctx, tx, command.CommandID); err != nil {
		return out, err
	}
	if err = checkChildStopPlanCollision(ctx, tx, command.CommandID); err != nil {
		return out, err
	}
	now := time.Now().UTC()
	receipt := seam.ChildStopReceipt{
		SchemaVersion: seam.ChildStopSchema, StopID: seam.NewOpaqueID(),
		OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(),
		Command: command, Producer: producer.identity,
		Child: evidence.Receipt.Child, Parent: evidence.Receipt.Destination,
		Outcome: seam.OutcomeCancelled, RequestDigest: digest, CreatedAt: now,
	}
	receiptJSON, err := json.Marshal(receipt)
	if err != nil || len(receiptJSON) > maxJournalPayload {
		return out, admissionProtocol("child_stop_bounds", "The child stop receipt exceeds its bound.")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO child_stop_intents(
  stop_id,operation_id,receipt_id,child_work_origin_id,producer_key,command_id,
  producer_revision,request_digest,request_json,receipt_json,created_at)
  VALUES(?,?,?,?,?,?,?,?,?,?,?)`, receipt.StopID, receipt.OperationID, receipt.ReceiptID,
		command.ChildWorkOriginID, key, command.CommandID, command.ProducerRevision,
		digest, string(request), string(receiptJSON), now.Format(time.RFC3339Nano)); err != nil {
		return out, err
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Info("conversation.child.stop_created", "module", "conversation", "child_work_origin_id", command.ChildWorkOriginID, "stop_id", receipt.StopID, "operation_id", receipt.OperationID, "receipt_id", receipt.ReceiptID, "producer_revision", command.ProducerRevision, "disposition", "stopped")
	return seam.ChildStopReply{Disposition: "stopped", Stop: &receipt}, nil
}
