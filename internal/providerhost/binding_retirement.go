package providerhost

import "github.com/jeffpierce/gormlin/internal/seam"

// A legacy command may continue only when its exact intent was durably
// accepted before provider-route-model-choice.v2. New commands use route-only
// enrollment and select a model at dispatch; they never create a binding.
func retiredBindingCreation() error {
	const message = "Model-binding commands are retired. Connect the account and route without a model, then choose a model in Chat. No new provider command was accepted."
	return seam.TypedError{
		Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, CauseType: seam.RefusalPolicyHold,
		UnderlyingCause: seam.UnderlyingCause{Source: "provider-route-model-choice.v2", Type: "binding_creation_retired", Message: message},
	}
}
