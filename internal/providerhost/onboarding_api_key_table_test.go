package providerhost

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The provider-to-route-and-origin table is a shared wire contract
// (contracts/catalog/onboarding-api-key.v1.md): a wrong row would pin a pasted
// credential to another vendor's route or origin. This covers every provider in
// the closed set, including the 2026-09-21 widening, and the refusal to guess an
// origin for an unregistered route.
func TestAPIKeyRouteAndBase(t *testing.T) {
	want := map[seam.APIKeyProvider]struct{ route, base string }{
		seam.APIKeyProviderOpenAI:                     {providerconfig.RouteTypeOpenAIAPIHTTP, "https://api.openai.com"},
		seam.APIKeyProviderAnthropic:                  {providerconfig.RouteTypeAnthropicAPIMessages, "https://api.anthropic.com"},
		seam.APIKeyProviderGemini:                     {providerconfig.RouteTypeGeminiAPIGenerateContent, "https://generativelanguage.googleapis.com"},
		seam.APIKeyProviderOllama:                     {providerconfig.RouteTypeOllamaSubscriptionCloudHTTP, "https://ollama.com"},
		seam.APIKeyProviderAnthropicSubscriptionToken: {providerconfig.RouteTypeAnthropicSubscriptionMessages, "https://api.anthropic.com"},
	}
	for _, provider := range seam.AllAPIKeyProviders() {
		if provider == seam.APIKeyProviderOpenAICompat {
			// The compat route has no fixed origin: the operator names the host,
			// so nothing may guess one.
			route, ok := apiKeyRoute(provider)
			if !ok || route != providerconfig.RouteTypeOpenAICompatHTTP {
				t.Fatalf("compat provider resolved route %q ok=%v", route, ok)
			}
			if base, baseOK := apiKeyBase(route); baseOK || base != "" {
				t.Fatalf("compat route resolved a fixed origin %q", base)
			}
			continue
		}
		expected, known := want[provider]
		if !known {
			t.Fatalf("provider %q is in the closed set but this table has no row for it", provider)
		}
		route, ok := apiKeyRoute(provider)
		if !ok || route != expected.route {
			t.Fatalf("provider %q resolved route %q ok=%v, want %q", provider, route, ok, expected.route)
		}
		base, baseOK := apiKeyBase(route)
		if !baseOK || base != expected.base {
			t.Fatalf("route %q resolved base %q ok=%v, want %q", route, base, baseOK, expected.base)
		}
	}
	if _, ok := apiKeyRoute(seam.APIKeyProvider("not-a-provider")); ok {
		t.Fatal("an unregistered provider resolved a route")
	}
	if base, ok := apiKeyBase("RT-NOT-REGISTERED"); ok || base != "" {
		t.Fatalf("an unregistered route resolved base %q ok=%v, want no origin", base, ok)
	}
}

// A refusal this file classifies must reach the wire as a registered value, so a
// frontend can render it as one glyph+word instead of parsing the message.
func TestAPIKeyRefusalCarriesRegisteredCause(t *testing.T) {
	err := apiKeyRefusal(seam.CodeCredentialUnavailable, "api_key_material_receipt_unavailable", seam.RefusalCredentialUnavailable)
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		t.Fatalf("apiKeyRefusal did not produce a seam.TypedError: %v", err)
	}
	if typed.Code != seam.CodeCredentialUnavailable {
		t.Fatalf("code = %q, want %q", typed.Code, seam.CodeCredentialUnavailable)
	}
	if typed.CauseType.Wire() != seam.RefusalCredentialUnavailable {
		t.Fatalf("cause_type = %q, want %q", typed.CauseType, seam.RefusalCredentialUnavailable)
	}
	if typed.UnderlyingCause.Type != "api_key_material_receipt_unavailable" {
		t.Fatalf("underlying cause type = %q, want the host cause name", typed.UnderlyingCause.Type)
	}
}

// Activate must not publish a binding for a route whose source policy would
// resolve a different credential than the one Verify protected.
func TestProtectedSourceWiredOnlyForProtectedRoutes(t *testing.T) {
	for _, route := range []string{providerconfig.RouteTypeOpenAIAPIHTTP,
		providerconfig.RouteTypeAnthropicAPIMessages, providerconfig.RouteTypeGeminiAPIGenerateContent,
		providerconfig.RouteTypeOllamaSubscriptionCloudHTTP} {
		if !protectedSourceWired(route, "") {
			t.Fatalf("route %q reads protected material but reported unwired", route)
		}
	}
	// The subscription route's blank-name source is still the Claude CLI credential
	// file. Naming the pasted-token kind, and only naming it, selects the protected
	// material this command verified (2026-09-21 ruling).
	if protectedSourceWired(providerconfig.RouteTypeAnthropicSubscriptionMessages, "") {
		t.Fatal("the subscription route's blank-name source is the credential file, not protected material")
	}
	if !protectedSourceWired(providerconfig.RouteTypeAnthropicSubscriptionMessages,
		credentialsource.AnthropicSubscriptionProtectedTokenSource) {
		t.Fatal("the named pasted-token source on the subscription route reported unwired")
	}
	// An unregistered kind is refused, never resolved to the route's default.
	if _, ok := enrollmentRouteFor(providerconfig.RouteTypeAnthropicSubscriptionMessages,
		credentialsource.OllamaProtectedAPIKeySource); ok {
		t.Fatal("a source kind registered for another route resolved on the subscription route")
	}
	// Activate states that kind for exactly the one provider whose route needs it.
	if kind := apiKeyEnrollmentSourceKind(seam.APIKeyProviderAnthropicSubscriptionToken); kind != credentialsource.AnthropicSubscriptionProtectedTokenSource {
		t.Fatalf("anthropic-subscription-token Activate named source kind %q", kind)
	}
	for _, provider := range []seam.APIKeyProvider{seam.APIKeyProviderOpenAI, seam.APIKeyProviderAnthropic,
		seam.APIKeyProviderGemini, seam.APIKeyProviderOllama} {
		if kind := apiKeyEnrollmentSourceKind(provider); kind != "" {
			t.Fatalf("provider %q named source kind %q; its route default already is protected material", provider, kind)
		}
	}
}
