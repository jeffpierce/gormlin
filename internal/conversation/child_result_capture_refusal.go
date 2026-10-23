package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func isPermanentChildCaptureRefusal(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeProtocolUnqualified && typed.Retryability == seam.RetryNever
}

func childCaptureRefusalCause(err error) (seam.Code, string, string) {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		kind := typed.UnderlyingCause.Type
		if kind == "" {
			kind = "child_result_source_unqualified"
		}
		message := strings.TrimSpace(typed.Message)
		if message == "" || len(message) > 512 {
			message = describeCaptureRefusal(kind)
		}
		return typed.Code, kind, message
	}
	return seam.CodeProtocolUnqualified, "child_result_source_unqualified", describeCaptureRefusal("child_result_source_unqualified")
}

func describeCaptureRefusal(kind string) string {
	switch kind {
	case "child_result_provider_receipt":
		return "The retained provider result receipt does not match its operation."
	case "child_result_provider_result_missing":
		return "The retained provider result is missing for this source receipt."
	case "source_changed":
		return "The retained outcome changed under an existing source receipt."
	case "child_result_source_coordinates", "child_result_source_identity", "capture_source":
		return "The child result source coordinates are incomplete or inconsistent."
	case "child_result_source_kind", "child_result_source_kind_unsupported":
		return "The retained child result source kind is unsupported."
	}
	words := strings.ReplaceAll(kind, "_", " ")
	return "The child result could not be qualified because " + words + "."
}

func (s *Store) settleChildResultCaptureRefusal(ctx context.Context, producer *WorkProducer, command seam.ChildResultCaptureCommand, cause error) (seam.ChildResultCaptureRefusal, bool, error) {
	var out seam.ChildResultCaptureRefusal
	if !isPermanentChildCaptureRefusal(cause) || producer == nil {
		return out, false, admissionProtocol("capture_refusal_not_permanent", "Only a permanent child result qualification refusal can settle.")
	}
	if err := producer.validFor(s); err != nil {
		return out, false, err
	}
	if err := validateChildResultCaptureCommand(command); err != nil {
		return out, false, err
	}
	digest, _, err := childResultCaptureDigest(command)
	if err != nil {
		return out, false, err
	}
	sourceJSON, err := json.Marshal(command.Source)
	if err != nil {
		return out, false, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, false, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, false, err
	}
	defer tx.Rollback()
	if err = producer.validFor(s); err != nil {
		return out, false, err
	}
	evidence, err := s.childOriginEvidenceTx(ctx, tx, producer, command.ChildWorkOriginID)
	if err != nil {
		return out, false, err
	}
	if out, err = readCaptureRefusalBySourceTx(ctx, tx, key, command.ChildWorkOriginID, command.Source); err == nil {
		if !sameRefusalSource(out, command.Source) {
			return seam.ChildResultCaptureRefusal{}, false, admissionConflict("capture_refusal_changed", "A settled refusal source changed its operation coordinates.")
		}
		return out, false, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return seam.ChildResultCaptureRefusal{}, false, err
	}
	if err = checkChildResultCommandCollision(ctx, tx, command.CommandID); err != nil {
		return seam.ChildResultCaptureRefusal{}, false, err
	}
	var sequence int64
	if err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(sequence),0)+1 FROM child_result_capture_refusals").Scan(&sequence); err != nil {
		return out, false, err
	}
	code, causeType, message := childCaptureRefusalCause(cause)
	now := time.Now().UTC()
	out = seam.ChildResultCaptureRefusal{SchemaVersion: seam.ChildResultCaptureRefusalSchema, RefusalID: seam.NewOpaqueID(), CommandID: command.CommandID,
		Sequence: sequence, ChildWorkOriginID: command.ChildWorkOriginID, ParentConversationID: evidence.Receipt.Destination.ConversationID,
		Child: evidence.Receipt.Child, Parent: evidence.Receipt.Destination, Source: command.Source, Decision: "refused_terminal", Code: code,
		CauseType: causeType, Cause: message, CreatedAt: now}
	childJSON, err := json.Marshal(out.Child)
	if err != nil {
		return seam.ChildResultCaptureRefusal{}, false, err
	}
	parentJSON, err := json.Marshal(out.Parent)
	if err != nil {
		return seam.ChildResultCaptureRefusal{}, false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO child_result_capture_refusals(refusal_id,command_id,sequence,child_work_origin_id,producer_key,parent_conversation_id,child_json,parent_json,source_kind,source_receipt_id,source_json,request_digest,cause_code,cause_type,cause_message,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		string(out.RefusalID), string(command.CommandID), sequence, string(command.ChildWorkOriginID), key, string(out.ParentConversationID), string(childJSON), string(parentJSON), command.Source.Kind, string(command.Source.ReceiptID), string(sourceJSON), digest, string(code), causeType, message, now.Format(time.RFC3339Nano)); err != nil {
		return seam.ChildResultCaptureRefusal{}, false, err
	}
	if err = producer.validFor(s); err != nil {
		return seam.ChildResultCaptureRefusal{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return seam.ChildResultCaptureRefusal{}, false, err
	}
	if s.log != nil {
		s.log.Info("conversation.child.result_capture_settled", "receipt", true, "module", "conversation", "operation_id", safeLogID(command.Source.OperationID),
			"child_origin_id", safeLogID(command.ChildWorkOriginID), "command_id", safeLogID(command.CommandID), "decision", "refused_terminal", "cause", message, "cause_type", causeType)
	}
	return out, true, nil
}

func readCaptureRefusalBySourceTx(ctx context.Context, q catalogReader, producerKey string, origin seam.OpaqueID, source seam.ChildResultSource) (seam.ChildResultCaptureRefusal, error) {
	var out seam.ChildResultCaptureRefusal
	var childJSON, parentJSON, sourceJSON, code, createdAt string
	err := q.QueryRow(ctx, `SELECT refusal_id,command_id,sequence,parent_conversation_id,child_json,parent_json,source_json,cause_code,cause_type,cause_message,created_at
		FROM child_result_capture_refusals WHERE child_work_origin_id=? AND source_kind=? AND source_receipt_id=? AND producer_key=?`,
		string(origin), source.Kind, string(source.ReceiptID), producerKey).Scan(&out.RefusalID, &out.CommandID, &out.Sequence, &out.ParentConversationID, &childJSON, &parentJSON, &sourceJSON, &code, &out.CauseType, &out.Cause, &createdAt)
	if err != nil {
		return out, err
	}
	out.SchemaVersion, out.ChildWorkOriginID, out.Source, out.Decision, out.Code = seam.ChildResultCaptureRefusalSchema, origin, source, "refused_terminal", seam.Code(code)
	if json.Unmarshal([]byte(childJSON), &out.Child) != nil || json.Unmarshal([]byte(parentJSON), &out.Parent) != nil || json.Unmarshal([]byte(sourceJSON), &out.Source) != nil {
		return seam.ChildResultCaptureRefusal{}, admissionProtocol("capture_refusal_corrupt", "The saved child capture refusal is inconsistent.")
	}
	out.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil || !validCaptureRefusal(out) {
		return seam.ChildResultCaptureRefusal{}, admissionProtocol("capture_refusal_corrupt", "The saved child capture refusal is inconsistent.")
	}
	return out, nil
}

func sameRefusalSource(refusal seam.ChildResultCaptureRefusal, source seam.ChildResultSource) bool {
	return refusal.Source == source
}

func validCaptureRefusal(refusal seam.ChildResultCaptureRefusal) bool {
	if refusal.RefusalID == "" || refusal.CommandID == "" || refusal.Sequence <= 0 || refusal.ChildWorkOriginID == "" ||
		refusal.ParentConversationID == "" || refusal.Parent.ConversationID != refusal.ParentConversationID || refusal.Decision != "refused_terminal" || refusal.CauseType == "" || refusal.Cause == "" ||
		len(refusal.CauseType) > 256 || len(refusal.Cause) > 512 || refusal.Code != seam.CodeProtocolUnqualified || refusal.CreatedAt.IsZero() {
		return false
	}
	return validateChildResultSource(refusal.Source) == nil
}
