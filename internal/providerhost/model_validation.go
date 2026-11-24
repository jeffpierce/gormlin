package providerhost

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func modelText(value string) bool {
	return len(value) <= 256 && strings.TrimSpace(value) != "" && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}

func modelError(code seam.Code, cause string) error {
	message := "Model binding change was not confirmed. Retain this request and retry the same command; read provider settings before starting a different change."
	refusal := seam.RefusalUnclassified
	switch code {
	case seam.CodeConfigStale, seam.CodeCommitConflict:
		refusal = seam.RefusalRevisionConflict
	case seam.CodeConfigConflict:
		refusal = seam.RefusalPolicyHold
	case seam.CodeProtocolUnqualified:
		refusal = seam.RefusalMalformedRequest
	case seam.CodeRouteUnavailable:
		refusal = seam.RefusalDependencyUnavailable
	case seam.CodeCancelled:
		refusal = seam.RefusalCancelled
	}
	return seam.TypedError{Code: code, Phase: seam.PhaseReconciliation, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, CauseType: refusal, UnderlyingCause: seam.UnderlyingCause{Source: "provider-model-admin", Type: cause, Message: message}}
}
