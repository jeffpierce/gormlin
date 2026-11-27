package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// dispatchCauseEvidence is what this codebase can say about why one dispatch
// attempt ended: the text to show and, when the failure was classified, the
// vocabulary that classification already uses.
type dispatchCauseEvidence struct {
	message string
	source  string
	kind    string
	reason  string
	code    string
}

// dispatchCauseFields is the cause evidence of one dispatch attempt, recorded
// beside the bounded type name the receipt already carries in "cause". The
// message is redacted by the operator-summary rule, not the weaker tool-output
// one: a cause can hold a Cookie header, a provider token or a URL's user-info,
// and this receipt is read by an operator. It is bounded by maxPolicyCauseBytes,
// the same limit and redactor the refusal receipts use. cause_message_bytes is
// the redacted length before that bound, so it measures what was redacted, not
// the raw error text.
func dispatchCauseFields(err error, failure *seam.TypedError, receiptCause string) []any {
	evidence, ok := dispatchCauseEvidenceOf(err, failure)
	if !ok {
		return nil
	}
	var fields []any
	if evidence.message != "" {
		full, bounded, truncated := boundPolicyCause(evidence.message)
		fields = append(fields, "cause_message", bounded, "cause_message_bytes", len(full),
			"cause_message_truncated", truncated)
	}
	if evidence.source != "" {
		fields = append(fields, "cause_source", evidence.source)
	}
	// The receipt's own "cause" is the type name. Repeat the classified type
	// only when it says something the type name does not.
	if evidence.kind != "" && evidence.kind != receiptCause {
		fields = append(fields, "cause_type", evidence.kind)
	}
	if evidence.reason != "" {
		fields = append(fields, "cause_reason", evidence.reason)
	}
	if evidence.code != "" {
		fields = append(fields, "cause_failure_code", evidence.code)
	}
	return fields
}

// dispatchCauseEvidenceOf reads the cause out of a dispatch failure. A terminal
// attempt can fail with no Go error at all: an adapter answers with a typed
// Failure while returning nil (Codex's standing-instruction validation), so the
// outcome's failure is the only evidence there is.
func dispatchCauseEvidenceOf(err error, failure *seam.TypedError) (dispatchCauseEvidence, bool) {
	if err == nil {
		if failure == nil {
			return dispatchCauseEvidence{}, false
		}
		underlying := failure.UnderlyingCause
		message := underlying.Message
		if message == "" {
			message = failure.Message
		}
		return dispatchCauseEvidence{message: message, source: underlying.Source, kind: underlying.Type,
			reason: underlying.Reason, code: string(failure.Code)}, true
	}
	evidence := dispatchCauseEvidence{message: err.Error()}
	// The interface the dispatch cause is already classified through
	// (cancellation_diagnostics.dispatchCause). A plain fmt wrap used to hide an
	// adapter's typed cause behind "*fmt.wrapError".
	var qualified interface{ DispatchCause() seam.UnderlyingCause }
	switch {
	case errors.As(err, &qualified):
		classified := qualified.DispatchCause()
		evidence.source, evidence.kind, evidence.reason = classified.Source, classified.Type, classified.Reason
	case errors.Is(err, context.Canceled):
		evidence.kind = "context_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		evidence.kind = "context_deadline_exceeded"
	default:
		var typed seam.TypedError
		if errors.As(err, &typed) {
			evidence.source = typed.UnderlyingCause.Source
			evidence.kind = typed.UnderlyingCause.Type
			evidence.reason = typed.UnderlyingCause.Reason
		}
	}
	return evidence, true
}
