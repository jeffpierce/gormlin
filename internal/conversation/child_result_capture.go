package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const childResultCaptureAction = "child-result-capture"

func childResultCaptureDigest(cmd seam.ChildResultCaptureCommand) (string, []byte, error) {
	body, err := json.Marshal(struct {
		Action  string                         `json:"action"`
		Command seam.ChildResultCaptureCommand `json:"command"`
	}{childResultCaptureAction, cmd})
	if err != nil || len(body) > seam.MaxWorkCommandBytes {
		return "", nil, admissionProtocol("capture_bounds", "The child result capture command exceeds its bound.")
	}
	h := sha256.Sum256(body)
	return hex.EncodeToString(h[:]), body, nil
}

func validateChildResultCaptureCommand(cmd seam.ChildResultCaptureCommand) error {
	for _, id := range []seam.OpaqueID{cmd.CommandID, cmd.ChildWorkOriginID, cmd.Source.OperationID, cmd.Source.ReceiptID, cmd.Source.DecisionCommandID, cmd.Source.RecoveryEventID} {
		if id != "" && !boundedIdentity(string(id), 512) {
			return admissionProtocol("capture_identity", "The child result capture identity is invalid.")
		}
	}
	if cmd.CommandID == "" || cmd.ChildWorkOriginID == "" || cmd.ProducerRevision <= 0 || cmd.Source.Kind == "" || cmd.Source.OperationID == "" || cmd.Source.ReceiptID == "" {
		return admissionProtocol("capture_shape", "The child result capture command is incomplete.")
	}
	switch cmd.Source.Kind {
	case "admission_decision":
		if cmd.Source.DecisionCommandID == "" || cmd.Source.RecoveryEventID != "" {
			return admissionProtocol("capture_source", "The admission decision source coordinates are invalid.")
		}
	case "provider_result", "conversation_result", "unadmitted_stop", "operator_work_stop", "native_local_abandon", "ordinary_local_abandon":
		if cmd.Source.DecisionCommandID != "" || cmd.Source.RecoveryEventID != "" {
			return admissionProtocol("capture_source", "The provider result source coordinates are invalid.")
		}
	case "recovered_completion", "recovery_retirement":
		if cmd.Source.RecoveryEventID == "" || cmd.Source.DecisionCommandID != "" {
			return admissionProtocol("capture_source", "The recovery source coordinates are invalid.")
		}
	default:
		return admissionProtocol("capture_source", "The child result source kind is invalid.")
	}
	return nil
}

func checkChildResultCommandCollision(ctx context.Context, q catalogReader, commandID seam.OpaqueID) error {
	var value string
	err := q.QueryRow(ctx, `SELECT command_id FROM child_result_captures WHERE command_id=? UNION ALL SELECT command_id FROM child_result_capture_refusals WHERE command_id=? UNION ALL SELECT command_id FROM child_result_deliveries WHERE command_id=? UNION ALL SELECT command_id FROM work_dispatch_decisions WHERE command_id=? UNION ALL SELECT command_id FROM work_invocations WHERE command_id=? UNION ALL SELECT command_id FROM work_continuation_invocations WHERE command_id=? UNION ALL SELECT command_id FROM dispatch_intents WHERE command_id=? UNION ALL SELECT command_id FROM operations WHERE command_id=? UNION ALL SELECT command_id FROM conversation_actions WHERE command_id=? UNION ALL SELECT command_id FROM work_origins WHERE command_id=? UNION ALL SELECT command_id FROM child_stop_intents WHERE command_id=? UNION ALL SELECT command_id FROM work_operator_stop_intents WHERE command_id=? UNION ALL SELECT command_id FROM work_execution_plans WHERE command_id=? LIMIT 1`, string(commandID), string(commandID), string(commandID), string(commandID), string(commandID), string(commandID), string(commandID), string(commandID), string(commandID), string(commandID), string(commandID), string(commandID), string(commandID)).Scan(&value)
	if err == nil {
		return admissionConflict("child_result_command_collision", "The child result command identity is already used.")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

func (s *Store) CaptureChildResult(ctx context.Context, producer *WorkProducer, command seam.ChildResultCaptureCommand) (seam.ChildResultObservation, error) {
	out, err := s.captureChildResult(ctx, producer, command)
	if err == nil || s == nil {
		return out, err
	}
	if isPermanentChildCaptureRefusal(err) {
		refusal, settledNow, settleErr := s.settleChildResultCaptureRefusal(ctx, producer, command, err)
		if settleErr == nil {
			if settledNow && s.log != nil {
				s.log.Warn("conversation.child.result_capture_refused", "module", "conversation", "command_id", safeLogID(command.CommandID),
					"child_origin_id", safeLogID(command.ChildWorkOriginID), "operation_id", safeLogID(command.Source.OperationID),
					"source_kind", command.Source.Kind, "source_receipt_id", safeLogID(command.Source.ReceiptID), "code", admissionErrorCode(err),
					"cause_type", refusal.CauseType, "cause", refusal.Cause)
			}
			return out, seam.ChildResultCaptureSettledError{RefusalID: refusal.RefusalID, Cause: err}
		}
		err = errors.Join(err, settleErr)
	}
	if s.log != nil {
		code, causeType, cause := childCaptureRefusalCause(err)
		s.log.Warn("conversation.child.result_capture_refused", "module", "conversation", "command_id", safeLogID(command.CommandID),
			"child_origin_id", safeLogID(command.ChildWorkOriginID), "operation_id", safeLogID(command.Source.OperationID),
			"source_kind", command.Source.Kind, "source_receipt_id", safeLogID(command.Source.ReceiptID), "code", code, "cause_type", causeType, "cause", cause)
	}
	return out, err
}

func (s *Store) captureChildResult(ctx context.Context, producer *WorkProducer, command seam.ChildResultCaptureCommand) (seam.ChildResultObservation, error) {
	var empty seam.ChildResultObservation
	if producer == nil {
		return empty, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(s); err != nil {
		return empty, err
	}
	if err := validateChildResultCaptureCommand(command); err != nil {
		return empty, err
	}
	digest, request, err := childResultCaptureDigest(command)
	if err != nil {
		return empty, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return empty, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	if err = producer.validFor(s); err != nil {
		return empty, err
	}
	var savedResult, savedDigest, savedRequest string
	err = tx.QueryRow(ctx, `SELECT result_id,request_digest,request_json FROM child_result_captures WHERE command_id=? AND producer_key=?`, string(command.CommandID), key).Scan(&savedResult, &savedDigest, &savedRequest)
	if err == nil {
		if len(savedRequest) > seam.MaxWorkCommandBytes || savedDigest != digest || savedRequest != string(request) {
			return empty, admissionConflict("capture_changed", "This capture command already has a different request.")
		}
		out, er := readChildResultTx(ctx, tx, producer, seam.OpaqueID(savedResult))
		if er != nil {
			return empty, er
		}
		if out.ChildWorkOriginID != command.ChildWorkOriginID || out.Source != command.Source {
			return empty, admissionProtocol("capture_association", "The saved capture belongs to a different child source.")
		}
		s.log.Info("conversation.child.result_capture_replayed", "module", "conversation", "command_id", command.CommandID, "result_id", out.ResultID, "receipt_id", out.ReceiptID)
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return empty, err
	}
	if err = checkChildResultCommandCollision(ctx, tx, command.CommandID); err != nil {
		return empty, err
	}
	if err = producer.validator(ctx, tx, producer.identity, command.ProducerRevision); err != nil {
		return empty, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The child result producer is unavailable.")
	}
	var principal seam.OpaqueID
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principal); err != nil {
		return empty, err
	}
	if principal != producer.identity.PrincipalID {
		return empty, producerUnavailable("principal_mismatch")
	}
	obs, err := resolveChildOutcomeTx(ctx, tx, producer, command.ChildWorkOriginID, command.Source)
	if err != nil {
		return empty, err
	}
	if obs.ChildWorkOriginID != command.ChildWorkOriginID || obs.Source != command.Source {
		return empty, admissionProtocol("source_association", "The child outcome source does not match the capture command.")
	}
	sourceDigest, err := childResultSourceDigest(obs)
	if err != nil {
		return empty, err
	}
	sourceObservation := obs
	var existing string
	err = tx.QueryRow(ctx, `SELECT result_id FROM child_result_observations WHERE child_work_origin_id=? AND source_kind=? AND source_receipt_id=?`, string(command.ChildWorkOriginID), command.Source.Kind, string(command.Source.ReceiptID)).Scan(&existing)
	if err == nil {
		obs, err = readChildResultTx(ctx, tx, producer, seam.OpaqueID(existing))
		if err != nil {
			return empty, err
		}
		if obs.SourceDigest != sourceDigest {
			if obs.FinalAssistantReport != nil || obs.FinalAssistantContent != nil {
				return empty, admissionProtocol("source_changed", "The source outcome changed for an existing receipt.")
			}
			// Preserve capture idempotency for immutable observations written
			// before the canonical final-report reference was added.
			legacy := sourceObservation
			legacy.FinalAssistantReport, legacy.FinalAssistantContent = nil, nil
			legacyDigest, digestErr := childResultSourceDigest(legacy)
			if digestErr != nil || legacyDigest != obs.SourceDigest {
				return empty, admissionProtocol("source_changed", "The source outcome changed for an existing receipt.")
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO child_result_captures(command_id,result_id,producer_key,request_digest,request_json,created_at) VALUES(?,?,?,?,?,?)`, string(command.CommandID), existing, key, digest, string(request), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return empty, err
		}
		if err = producer.validFor(s); err != nil {
			return empty, err
		}
		if err = tx.Commit(); err != nil {
			return empty, err
		}
		s.log.Info("conversation.child.result_capture_deduplicated", "module", "conversation", "command_id", command.CommandID, "result_id", obs.ResultID, "source_receipt_id", obs.Source.ReceiptID)
		return obs, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return empty, err
	}
	now := time.Now().UTC()
	var sequence int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(MAX(result_sequence),0)+1 FROM child_result_observations`).Scan(&sequence); err != nil {
		return empty, err
	}
	obs.SchemaVersion = seam.ChildResultSchema
	obs.ResultID = seam.NewOpaqueID()
	obs.ReceiptID = seam.NewOpaqueID()
	obs.ResultSequence = sequence
	obs.Producer = producer.identity
	obs.SourceDigest = sourceDigest
	obs.CreatedAt = now
	body, err := json.Marshal(obs)
	if err != nil || len(body) > 8<<20 {
		return empty, admissionProtocol("capture_bounds", "The child result observation exceeds its bound.")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO child_result_observations(result_id,receipt_id,result_sequence,child_work_origin_id,producer_key,source_kind,source_operation_id,source_receipt_id,request_digest,observation_json,source_digest,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, obs.ResultID, obs.ReceiptID, sequence, obs.ChildWorkOriginID, key, obs.Source.Kind, obs.Source.OperationID, obs.Source.ReceiptID, digest, string(body), sourceDigest, now.Format(time.RFC3339Nano)); err != nil {
		return empty, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO child_result_captures(command_id,result_id,producer_key,request_digest,request_json,created_at) VALUES(?,?,?,?,?,?)`, command.CommandID, obs.ResultID, key, digest, string(request), now.Format(time.RFC3339Nano)); err != nil {
		return empty, err
	}
	if err = producer.validFor(s); err != nil {
		return empty, err
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	s.log.Info("conversation.child.result_captured", "module", "conversation", "command_id", command.CommandID, "result_id", obs.ResultID, "receipt_id", obs.ReceiptID, "result_sequence", obs.ResultSequence, "child_origin_id", obs.ChildWorkOriginID, "source_kind", obs.Source.Kind, "source_operation_id", obs.Source.OperationID, "source_receipt_id", obs.Source.ReceiptID, "outcome", obs.Outcome)
	return obs, nil
}
