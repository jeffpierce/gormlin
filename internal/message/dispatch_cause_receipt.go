package message

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxDispatchCauseLogBytes bounds a dispatch failure's own message on a log
// receipt. The receipt keeps its bounded type name as "cause"; this adds the
// reason without letting a provider or dependency error become an unbounded
// log field. policyCauseEllipsis marks a cut, like the refusal receipts.
const maxDispatchCauseLogBytes = 512

// dispatchCauseFields is the cause evidence of one dispatch attempt: the
// error's own message (redacted as log text, bounded) and, when the error's
// chain carries a cause this codebase already classifies that the type name
// does not show, that classified cause. cause_type stays the type name it
// always was, so existing readers are unaffected.
func dispatchCauseFields(err error, causeType string) []any {
	if err == nil {
		return nil
	}
	text, _ := diag.RedactText(err.Error())
	size := len(text)
	truncated := false
	if size > maxDispatchCauseLogBytes {
		cut := maxDispatchCauseLogBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + policyCauseEllipsis
		truncated = true
	}
	fields := []any{"cause_message", text, "cause_message_bytes", size, "cause_message_truncated", truncated}
	if typed := classifiedChainCause(err); typed != "" && typed != causeType {
		fields = append(fields, "cause_chain", typed)
	}
	return fields
}

// classifiedChainCause names the cause this codebase already classifies
// anywhere in err's chain, so a plain fmt wrap cannot hide a cancellation or a
// typed provider error behind "*fmt.wrapError". A typed cause is what
// typedCauseType already reports, so this is empty for a typed error itself.
func classifiedChainCause(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "context_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "context_deadline_exceeded"
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typedCauseType(typed)
	}
	return ""
}
