package message

import "github.com/jeffpierce/gormlin/internal/seam"

// permissionTierFailure refuses a send whose tier cannot be resolved. The
// cause names the field; there is no fallback tier.
func permissionTierFailure(err error) seam.TypedError {
	return seam.TypedError{Code: seam.CodeConfigInvalid, Phase: seam.PhaseValidation,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationUserAction,
		Message:         "The permission tier is invalid or missing. Choose plan, project, or full in Admin before sending work.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.permission_tier", Type: "permission_tier_unresolved", Message: err.Error()}}
}
