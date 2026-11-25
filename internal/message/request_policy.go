package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) acceptanceRevision(ctx context.Context) (seam.ConfigRevision, error) {
	if a.readConfigRevision != nil {
		return a.readConfigRevision(ctx)
	}
	return a.configRevision, nil
}

func policyUnavailable(err error) seam.TypedError {
	return seam.TypedError{Code: seam.CodePolicyUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message:         "Request settings could not be verified. No provider request was sent.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.policy", Type: "policy_unavailable", Message: err.Error()}}
}

// admissionFailure is the typed failure for a usage admission that refused.
// Ceiling and policy codes pass through; an error that already carries its own
// code (conversation busy, missing, ...) keeps it, so its outcome class is its
// own; only an untyped error becomes "policy could not be checked"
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
		if a.log != nil {
			a.log.Warn("message: usage admission failed; request not sent", "module", "message", "receipt", true, "decision_point", "usage_admission",
				"operation_id", job.op.operationID, "conversation_id", job.cmd.ConversationID,
				"cause_type", typedCauseType(err), "cause", err.Error(), "effect", "no provider request was sent")
		}
		return policyUnavailable(err)
	}
	if a.log != nil {
		a.log.Info("usage admission refused with its own code", "module", "message", "operation_id", job.op.operationID,
			"conversation_id", job.cmd.ConversationID, "error_code", typed.Code, "cause", err.Error())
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
