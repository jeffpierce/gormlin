package codex

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func nativeRequestPreparationFailure(err error) (seam.TypedError, bool) {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Source == "provider.codex.request" &&
		typed.UnderlyingCause.Type == "turn_start_rejected" && typed.Phase == seam.PhaseValidation {
		return typed, true // a definitive turn/start refusal: no turn ran
	}
	if !errors.As(err, &typed) || typed.UnderlyingCause.Source != "provider.codex.broker" {
		return seam.TypedError{}, false
	}
	message := ""
	switch typed.UnderlyingCause.Type {
	case "request_payload_too_large":
		message = "The native Codex request is larger than Codex's 7.9 MB request limit even after Gormlin shrank its images and bounded its history. No model turn was sent. Remove large attachments or start a new conversation; the log line \"managed Codex request rejected before dispatch\" has the byte counts."
	case "request_marshal_failed":
		message = "Gormlin could not encode the native Codex request. No model turn was sent. Your saved conversation is retained."
	case "request_identity_unreadable":
		message = "Gormlin could not prepare the native Codex request identifiers. No model turn was sent. Your saved conversation is retained."
	default:
		return seam.TypedError{}, false
	}
	return seam.TypedError{
		Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message:         message,
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.request", Type: typed.UnderlyingCause.Type},
	}, true
}
