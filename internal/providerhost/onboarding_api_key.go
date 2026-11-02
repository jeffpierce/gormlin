package providerhost

import (
	"errors"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// apiKeyRoute is the provider-to-route table of
// contracts/catalog/onboarding-api-key.v1.md. The 2026-09-21 widening adds two
// rows. anthropic-subscription-token deliberately resolves to the subscription
// route, not RT-ANTHROPIC-API-MESSAGES: a setup-token value is a subscription
// credential and may not qualify the API route. ollama resolves to the cloud
// relay route it already shares a credential class with.
func apiKeyRoute(provider seam.APIKeyProvider) (string, bool) {
	switch provider {
	case seam.APIKeyProviderOpenAI:
		return providerconfig.RouteTypeOpenAIAPIHTTP, true
	case seam.APIKeyProviderAnthropic:
		return providerconfig.RouteTypeAnthropicAPIMessages, true
	case seam.APIKeyProviderGemini:
		return providerconfig.RouteTypeGeminiAPIGenerateContent, true
	case seam.APIKeyProviderOllama:
		return providerconfig.RouteTypeOllamaSubscriptionCloudHTTP, true
	case seam.APIKeyProviderAnthropicSubscriptionToken:
		return providerconfig.RouteTypeAnthropicSubscriptionMessages, true
	case seam.APIKeyProviderOpenAICompat:
		return providerconfig.RouteTypeOpenAICompatHTTP, true
	default:
		return "", false
	}
}

// apiKeyBase is each route's fixed official origin. An unrecognized route has no
// base: it must not inherit another provider's origin.
func apiKeyBase(route string) (string, bool) {
	switch route {
	case providerconfig.RouteTypeOpenAIAPIHTTP:
		return "https://api.openai.com", true
	case providerconfig.RouteTypeAnthropicAPIMessages,
		providerconfig.RouteTypeAnthropicSubscriptionMessages:
		return "https://api.anthropic.com", true
	case providerconfig.RouteTypeGeminiAPIGenerateContent:
		return "https://generativelanguage.googleapis.com", true
	case providerconfig.RouteTypeOllamaSubscriptionCloudHTTP:
		return "https://ollama.com", true
	default:
		return "", false
	}
}

// apiKeyEnrollmentSourceKind is the credential source kind this Connect states
// explicitly on the enrollment it builds, for a provider whose route has more
// than one registered source and where the blank name means a different one.
//
// anthropic-subscription-token is that case: its route's blank name is the
// Claude CLI credential file, so naming the pasted-token kind is what keeps this
// command's selected material the credential the binding resolves. The other
// providers' routes already default to their protected material, so they state
// nothing and their enrollment shape is unchanged.
func apiKeyEnrollmentSourceKind(provider seam.APIKeyProvider) string {
	if provider == seam.APIKeyProviderAnthropicSubscriptionToken {
		return credentialsource.AnthropicSubscriptionProtectedTokenSource
	}
	return ""
}

// protectedSourceWired reports whether the enrollment source policy this Connect
// will actually use — the route's default, or the source kind it names — reads
// the protected material Connect stored. enrollment_route.go owns that policy;
// this only reads it, so the two files cannot disagree about which credential a
// binding would resolve.
func protectedSourceWired(route, sourceKind string) bool {
	policy, ok := enrollmentRouteFor(route, sourceKind)
	return ok && policy.protectedAPI
}

// apiKeyRefusal classifies one enrollment refusal for the 2026-09-21 refusal
// vocabulary amendment of contracts/catalog/wire-contract.v1.md. enrollment_
// validation.go stays the single owner of the typed error's shape; this only
// copies a value from the closed seam vocabulary onto it, so a frontend can
// render the refusal as one glyph+word without parsing the message. An
// unregistered value is dropped by seam at the wire boundary.
func apiKeyRefusal(code seam.Code, cause string, refusal seam.RefusalCause) error {
	err := enrollmentError(code, cause)
	var typed seam.TypedError
	if errors.As(err, &typed) {
		typed.CauseType = refusal
		return typed
	}
	return err
}
