package main

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

func similarityCoverageUnavailable(reason string) error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryExplicitPolicyOnly,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:   "Similarity coverage is unavailable on this host.",
		CauseType: seam.RefusalDependencyUnavailable,
		UnderlyingCause: seam.UnderlyingCause{Source: "palace.similarity", Type: reason, Reason: reason,
			Message: "The index-coverage service is not wired."}}
}