package conversation

import (
	"context"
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
	if !isPermanentChildCaptureRefusal(cause) {
		return out, false, admissionProtocol("capture_refusal_not_permanent", "Only a permanent child result qualification refusal can settle.")
	}
	if err := producer.validFor(s); err != nil {
		return out, false, err
	}
	if err := validateChildResultCaptureCommand(command); err != nil {
		return out, false, err
	}
	evidence, err := s.childOriginEvidenceTx(ctx, nil, producer, command.ChildWorkOriginID)
	if err != nil {
		return out, false, err
	}
	st, err := s.children()
	if err != nil {
		return out, false, err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, r := range st.refusals {
		if r.ChildWorkOriginID == command.ChildWorkOriginID && r.Source.Kind == command.Source.Kind && r.Source.ReceiptID == command.Source.ReceiptID {
			if !sameRefusalSource(r, command.Source) {
				return seam.ChildResultCaptureRefusal{}, false, admissionConflict("capture_refusal_changed", "A settled refusal source changed its operation coordinates.")
			}
			return r, false, nil
		}
	}
	code, causeType, message := childCaptureRefusalCause(cause)
	out = seam.ChildResultCaptureRefusal{SchemaVersion: seam.ChildResultCaptureRefusalSchema, RefusalID: seam.NewOpaqueID(), CommandID: command.CommandID,
		Sequence: int64(len(st.refusals)) + 1, ChildWorkOriginID: command.ChildWorkOriginID, ParentConversationID: evidence.Receipt.Destination.ConversationID,
		Child: evidence.Receipt.Child, Parent: evidence.Receipt.Destination, Source: command.Source, Decision: "refused_terminal", Code: code,
		CauseType: causeType, Cause: message, CreatedAt: time.Now().UTC()}
	st.refusals = append(st.refusals, out)
	if s.log != nil {
		s.log.Info("conversation.child.result_capture_settled", "module", "conversation", "operation_id", safeLogID(command.Source.OperationID),
			"child_origin_id", safeLogID(command.ChildWorkOriginID), "command_id", safeLogID(command.CommandID), "decision", "refused_terminal", "cause", message, "cause_type", causeType)
	}
	return out, true, nil
}

// captureRefused reports whether a source of this child was already settled
// as a permanent refusal in this process.
func (s *Store) captureRefused(origin seam.OpaqueID, source seam.ChildResultSource) bool {
	st, err := s.children()
	if err != nil {
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, r := range st.refusals {
		if r.ChildWorkOriginID == origin && r.Source.Kind == source.Kind && r.Source.ReceiptID == source.ReceiptID {
			return true
		}
	}
	return false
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
