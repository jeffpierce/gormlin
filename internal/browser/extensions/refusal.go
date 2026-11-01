package extensions

import "github.com/jeffpierce/gormlin/internal/seam"

// refused is a refusal of what the operator supplied. The bridge logs it as a
// receipt and the panel shows message; it is not a host fault.
func refused(message string) error {
	return seam.TypedError{Code: seam.CodeBrowserExtensionRefused, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message, CauseType: seam.RefusalContentRefused,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/browser/extensions", Type: "extension_content_refused"}}
}
