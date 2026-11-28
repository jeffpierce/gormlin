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
// beside the bounded type name the receipt already carries in "cause". Every
// string here is text a host, an adapter or the classifier supplied, never a
// Gormlin constant, and each is written through boundPolicyCause: the
// operator-summary redactor, not the weaker tool-output one. A cause can hold a
// Cookie header, a provider token or a URL's user-info, and this receipt is read
// by an operator. cause_message_bytes is the redacted length before the bound,
// so it measures what was redacted, not the raw error text.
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
		fields = appendBoundedCauseField(fields, "cause_source", evidence.source)
	}
	// The receipt's own "cause" is the type name. Repeat the classified type
	// only when it says something the type name does not.
	if evidence.kind != "" && evidence.kind != receiptCause {
		fields = appendBoundedCauseField(fields, "cause_type", evidence.kind)
	}
	if evidence.reason != "" {
		fields = appendBoundedCauseField(fields, "cause_reason", evidence.reason)
	}
	if evidence.code != "" {
		fields = appendBoundedCauseField(fields, "cause_failure_code", evidence.code)
	}
	return fields
}

// appendBoundedCauseField is the only way this file adds a cause string.
// Writing one verbatim is the defect this receipt was fixed for twice: the
// fields looked bounded, but cause_type and cause_reason are copied from a host
// error body (openaicompat/failure.go:107,129) and only shortened by
// openai/stream_error.go:63-74, whose lowercase token rule still admits
// sk-ant-…, sk-proj-… and ghp_… shapes.
func appendBoundedCauseField(fields []any, key, value string) []any {
	_, bounded, _ := boundPolicyCause(value)
	return append(fields, key, bounded)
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
		// The typed failure's own sentence is Gormlin's; the underlying message
		// can be provider response text, which can echo the prompt.
		underlying := failure.UnderlyingCause
		message := failure.Message
		if message == "" {
			message = underlying.Message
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
	// An adapter can answer with a Go error and a typed outcome failure at the
	// same time (codex adapter.go:200, message/usage.go:120). The error names the
	// message, but the failure carries the class the operator needs; the earlier
	// round dropped it on this branch.
	if failure != nil {
		evidence.code = string(failure.Code)
	}
	return evidence, true
}
