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
