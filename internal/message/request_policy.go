package message

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) acceptanceRevision(ctx context.Context) (seam.ConfigRevision, error) {
	if a.readConfigRevision != nil {
		return a.readConfigRevision(ctx)
	}
	return a.configRevision, nil
}

// maxPolicyCauseBytes bounds the cause a refusal puts in its operator message
// and wire cause (gormlin_bugs:291). A dependency error can be several KB of
// transcript; the chat row must stay readable. The WARN receipt for the same
// refusal still logs the full redacted cause with cause_bytes and
// cause_truncated.
const maxPolicyCauseBytes = 500

// policyCauseEllipsis marks a cause that was cut to fit maxPolicyCauseBytes.
const policyCauseEllipsis = "…"

// policyCauseText redacts the error for an operator-facing refusal and returns
// the full redacted text beside the bounded form. A cut happens on a UTF-8 rune
// boundary so the bounded text stays valid UTF-8.
func policyCauseText(err error) (full, bounded string, truncated bool) {
	return boundPolicyCause(err.Error())
}

// boundPolicyCause is policyCauseText for cause text that did not come from a
// Go error (a typed failure's own sentence), so every operator-facing cause is
// redacted by the same stricter rule and bounded by the same limit.
func boundPolicyCause(text string) (full, bounded string, truncated bool) {
	full, _ = diag.RedactOperatorSummary(text)
	if len(full) <= maxPolicyCauseBytes {
		return full, full, false
	}
	cut := maxPolicyCauseBytes
	for cut > 0 && !utf8.RuneStart(full[cut]) {
		cut--
	}
	return full, full[:cut] + policyCauseEllipsis, true
}

// policyCauseReceipt is the refusal WARN's cause evidence: the full redacted
// cause, its size in bytes, and whether the bounded message was cut.
func policyCauseReceipt(err error) (cause string, causeBytes int, causeTruncated bool) {
	full, _, truncated := policyCauseText(err)
	return full, len(full), truncated
}

func policyUnavailable(step, detail string, err error) seam.TypedError {
	_, cause, _ := policyCauseText(err)
	message := fmt.Sprintf("%s: %s", detail, cause)
	return seam.TypedError{Code: seam.CodePolicyUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message:         message + ". The next provider request was not sent.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.policy", Type: step, Message: message}}
}

// admissionFailure is the typed failure for a usage admission that refused.
// Ceiling and policy codes pass through; an error that already carries its own
// code (conversation busy, missing, ...) keeps it, so its outcome class is its
// own; only an untyped error is classified as policy unavailable
// (gormlin_bugs:284: that label now ends as a failure, not a hold).
//
// A ceiling that could not be READ never reaches here: the usage store admits
// the request and logs usage.policy.unavailable_continued (gormlin:189 #7).
// The untyped errors left are an attempt that already exists (a repeated paid
// request), an incomplete attribution (no credential or billing lane), or a
// parked turn whose consent could not be qualified; none of them can be sent.
func (a *Authority) admissionFailure(job *dispatchJob, err error) seam.TypedError {
	typed, known := policyFailure(err)
	if known {
		return typed
	}
	if typed.Code == "" {
		typed = policyUnavailable("usage_admission",
			fmt.Sprintf("Usage admission failed for conversation %s", job.cmd.ConversationID), err)
		if a.log != nil {
			cause, causeBytes, causeTruncated := policyCauseReceipt(err)
			a.logWith(job.op.operationID, job.op.traceID).Warn("message: usage admission failed; request not sent",
				"receipt", true, "decision_point", "usage_admission", "operation_id", job.op.operationID, "conversation_id", job.cmd.ConversationID,
				"cause_type", typedCauseType(err), "cause", cause, "cause_bytes", causeBytes, "cause_truncated", causeTruncated,
				"effect", "turn not sent")
		}
		return typed
	}
	if a.log != nil {
		cause, causeBytes, causeTruncated := policyCauseReceipt(err)
		a.log.Info("usage admission refused with its own code", "module", "message", "operation_id", job.op.operationID,
			"conversation_id", job.cmd.ConversationID, "error_code", typed.Code, "cause", cause, "cause_bytes", causeBytes, "cause_truncated", causeTruncated)
	}
	return typed
}

func policyFailure(err error) (seam.TypedError, bool) {
	var value seam.TypedError
	if !errors.As(err, &value) {
		var pointer *seam.TypedError
		if !errors.As(err, &pointer) || pointer == nil {
			return seam.TypedError{}, false
		}
		value = *pointer
	}
	return value, value.Code == seam.CodeRequestLimit || value.Code == seam.CodeTimeLimit || value.Code == seam.CodeMoneyLimit || value.Code == seam.CodePolicyUnavailable
}
