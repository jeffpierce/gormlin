package conversation

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func isPermanentChildCaptureRefusal(err error) bool {
	var incompleteRollover rolloverEvidenceError
	if errors.As(err, &incompleteRollover) {
		return false
	}
	var rolloverEvidence childRolloverEvidenceError
	if errors.As(err, &rolloverEvidence) {
		return false
	}
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeProtocolUnqualified && typed.Retryability == seam.RetryNever
}

func childCaptureRefusalCause(err error) (seam.Code, string, string) {
	var incompleteRollover rolloverEvidenceError
	if errors.As(err, &incompleteRollover) {
		message, _ := diag.RedactOperatorSummary(strings.TrimSpace(strings.SplitN(err.Error(), "\n", 2)[0]))
		if message == "" || len(message) > 512 {
			message = "Rollover evidence is incomplete; retry after it is repaired."
		}
		return seam.CodeRouteUnavailable, "rollover_evidence_unavailable", message
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		kind := typed.UnderlyingCause.Type
		if kind == "" {
			kind = "child_result_source_invalid"
		}
		message := strings.TrimSpace(strings.SplitN(typed.Message, "\n", 2)[0])
		if i := strings.IndexAny(message, "{<"); i >= 0 {
			message = message[:i] + "[content omitted]"
		}
		message, _ = diag.RedactOperatorSummary(message)
		if message == "" || len(message) > 512 {
			message = describeCaptureRefusal(kind)
		}
		return typed.Code, kind, message
	}
	return seam.CodeProtocolUnqualified, "child_result_source_invalid", describeCaptureRefusal("child_result_source_invalid")
}

func describeCaptureRefusal(kind string) string {
	switch kind {
	case "child_result_provider_receipt":
		return "The retained provider result does not match its operation."
	case "child_result_provider_result_missing":
		return "The retained provider result is missing for this source receipt."
	case "source_changed":
		return "The retained outcome changed under an existing source."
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
	if !isPermanentChildCaptureRefusal(cause) {
		return out, false, admissionProtocol("capture_refusal_not_permanent", "Only a permanent child result qualification refusal can settle.")
	}
	if err := producer.validFor(s); err != nil {
		return out, false, err
	}
	if err := validateChildResultCaptureCommand(command); err != nil {
		return out, false, err
	}
	evidence, err := s.readChildOriginEvidence(ctx, producer, command.ChildWorkOriginID)
	if err != nil {
		return out, false, err
	}
	code, causeType, message := childCaptureRefusalCause(cause)
	out = seam.ChildResultCaptureRefusal{SchemaVersion: seam.ChildResultCaptureRefusalSchema, RefusalID: seam.NewOpaqueID(), CommandID: command.CommandID,
		ChildWorkOriginID: command.ChildWorkOriginID, ParentConversationID: evidence.Receipt.Destination.ConversationID,
		Child: evidence.Receipt.Child, Parent: evidence.Receipt.Destination, Source: command.Source, Decision: "refused_terminal", Code: code,
		CauseType: causeType, Cause: message, CreatedAt: time.Now().UTC()}
	out, fresh, err := s.persistCaptureRefusal(ctx, producer.identity, command, out)
	if err != nil || !fresh {
		return out, fresh, err
	}
	st, err := s.children()
	if err != nil {
		return out, false, err
	}
	st.mu.Lock()
	st.refusals = append(st.refusals, out)
	if rec, ok := st.origins[out.ChildWorkOriginID]; ok {
		rec.CaptureRefusals = append(rec.CaptureRefusals, out)
		st.origins[out.ChildWorkOriginID] = rec
	}
	if out.Sequence > st.refusalSeq {
		st.refusalSeq = out.Sequence
	}
	st.mu.Unlock()
	notifyState(seam.StateTopicCaptureRefusals, string(out.ParentConversationID), out.Sequence)
	if s.log != nil {
		s.log.Info("conversation.child.result_capture_settled", "module", "conversation", "operation_id", safeLogID(command.Source.OperationID),
			"child_origin_id", safeLogID(command.ChildWorkOriginID), "command_id", safeLogID(command.CommandID), "decision", "refused_terminal", "cause", message, "cause_type", causeType)
	}
	return out, true, nil
}

// captureRefused checks retained job facts; an unreadable job is not absence.
func captureRefused(rows []seam.ChildResultCaptureRefusal, origin seam.OpaqueID, source seam.ChildResultSource) (bool, error) {
	for _, r := range rows {
		if r.ChildWorkOriginID == origin && r.Source.Kind == source.Kind && r.Source.ReceiptID == source.ReceiptID {
			if r.Source != source {
				return false, admissionConflict("capture_refusal_source_changed", "The saved child failure belongs to a different source.")
			}
			return true, nil
		}
	}
	return false, nil
}
