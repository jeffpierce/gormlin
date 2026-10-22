package codex

import "github.com/jeffpierce/gormlin/internal/seam"

const capturedTransportRequired = "captured_protocol_auth_requires_managed_transport"

func isCapturedProtocolCredential(credential seam.CredentialHandle) bool {
	_, ok := credential.(seam.CodexProtocolCredential)
	return ok
}

func capturedTransportFailure() *seam.TypedError {
	return &seam.TypedError{Code: seam.CodeCredentialUnavailable, Phase: seam.PhaseCredential,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention,
		Message:         "The captured Codex credential requires its authenticated native transport.",
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex", Type: capturedTransportRequired}}
}
