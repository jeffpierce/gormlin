package providerhost

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type enrollmentRoute struct {
	descriptor   providerconfig.RouteTypeDescriptor
	sourceKind   string
	local        bool
	relay        bool
	fileSource   bool
	native       bool
	protectedAPI bool
}

// enrollmentRouteFor resolves one route's source policy. A caller that states an
// explicit credential source kind gets exactly that kind's policy; a caller that
// states none gets the route's documented blank-name default. The two are
// separate tables on purpose: the blank name keeps meaning the Claude CLI
// credential file on the subscription route, and a second source on that route is
// reached by naming it, never by overloading the blank name.
//
// An explicit kind that is not registered for this exact route is refused rather
// than quietly resolved to the default, so a caller cannot bind a route to a
// credential it did not name.
func enrollmentRouteFor(id, sourceKind string) (enrollmentRoute, bool) {
	canonical, ok := canonicalEnrollmentRouteID(id)
	if !ok {
		return enrollmentRoute{}, false
	}
	d, ok := providerconfig.DefaultRegistry().Lookup(canonical)
	if !ok {
		return enrollmentRoute{}, false
	}
	route, ok := enrollmentDefaultSourceFor(canonical, d)
	if !ok || sourceKind == "" || sourceKind == route.sourceKind {
		return route, ok
	}
	return enrollmentExplicitSourceFor(canonical, d, sourceKind)
}

// enrollmentExplicitSourceFor is the registered (route, source kind) table for
// sources a caller must name to select. Decision 2026-09-21: the onboarding
// api-key Activate path for provider anthropic-subscription-token names
// anthropic.subscription-protected-token.v1 on the subscription route, so its
// pasted-and-verified protected token is the credential the binding resolves,
// while an Admin enrollment of the same route that names nothing still reaches
// the Claude CLI credential file. One route, two named sources, no overloading.
func enrollmentExplicitSourceFor(canonical string, d providerconfig.RouteTypeDescriptor, sourceKind string) (enrollmentRoute, bool) {
	if canonical == providerconfig.RouteTypeAnthropicSubscriptionMessages &&
		sourceKind == credentialsource.AnthropicSubscriptionProtectedTokenSource {
		// protectedAPI, not fileSource: the material store holds this token under
		// the enrolling credential_source_id, so the locator is protected_material
		// (enrollment_plan.go) and the endpoint stays the route's fixed origin.
		return enrollmentRoute{descriptor: d, sourceKind: sourceKind, protectedAPI: true}, true
	}
	return enrollmentRoute{}, false
}

// enrollmentDefaultSourceFor returns the route's default source policy: the one
// that applies when the request names neither a source kind nor an environment
// variable.
func enrollmentDefaultSourceFor(canonical string, d providerconfig.RouteTypeDescriptor) (enrollmentRoute, bool) {
	switch canonical {
	case providerconfig.RouteTypeAnthropicSubscriptionMessages:
		// The blank name still means the native Claude CLI credential file. The
		// pasted-token source on this same route is selected by name in
		// enrollmentExplicitSourceFor, so this default is never reinterpreted.
		return enrollmentRoute{descriptor: d, sourceKind: credentialsource.AnthropicVendorObserver, fileSource: true}, true
	case providerconfig.RouteTypeAnthropicAPIMessages:
		return enrollmentRoute{descriptor: d, sourceKind: credentialsource.AnthropicProtectedAPIKeySource, protectedAPI: true}, true
	case providerconfig.RouteTypeOpenAISubscriptionResponses:
		return enrollmentRoute{descriptor: d, sourceKind: credentialsource.OpenAISubscriptionSource, protectedAPI: true}, true
	case providerconfig.RouteTypeOpenAISubscriptionAppServer:
		return enrollmentRoute{descriptor: d, sourceKind: credentialsource.CodexVendorObserver, fileSource: true, native: true}, true
	case providerconfig.RouteTypeOpenAIAPIHTTP:
		return enrollmentRoute{descriptor: d, sourceKind: credentialsource.OpenAIProtectedAPIKeySource, protectedAPI: true}, true
	case providerconfig.RouteTypeGeminiAPIGenerateContent:
		return enrollmentRoute{descriptor: d, sourceKind: credentialsource.GeminiProtectedAPIKeySource, protectedAPI: true}, true
	case providerconfig.RouteTypeOpenAICompatHTTP:
		// Pasted key only: one protected key per host account. No environment
		// source exists for this route, so a named variable is refused.
		return enrollmentRoute{descriptor: d, sourceKind: credentialsource.OpenAICompatProtectedAPIKeySource, protectedAPI: true}, true
	case providerconfig.RouteTypeOllamaLocalProxy:
		return enrollmentRoute{descriptor: d, sourceKind: credentialsource.OllamaLocalPolicySource, local: true}, true
	case providerconfig.RouteTypeOllamaSubscriptionCloudHTTP:
		// The host-only Activate consumer of onboarding-api-key.v1 names no
		// environment variable: it has a verified exact source identity and the
		// material it protected under that credential_source_id, exactly like the
		// three metered API-key routes above. Admin/bridge enrollment of this route
		// still names a variable and reaches the env source in
		// enrollmentRouteForRequest, so neither policy can read the other's
		// credential.
		return enrollmentRoute{descriptor: d, sourceKind: credentialsource.OllamaProtectedAPIKeySource, protectedAPI: true}, true
	case providerconfig.RouteTypeOllamaSubscriptionLocalRelay:
		return enrollmentRoute{descriptor: d, sourceKind: credentialsource.OllamaLocalAccountSource, relay: true}, true
	default:
		return enrollmentRoute{}, false
	}
}

// enrollmentRouteForRequest keeps each route's supported source policies
// distinct, deriving all of them from the frozen request so validation and
// planning cannot disagree.
//
// An explicit CredentialSourceKind names the source outright and settles the
// policy; nothing later re-policies it. Otherwise an empty environment name
// keeps the route's default source: verified protected material for the HTTPS
// pasted-key routes (the three metered API-key routes and the Ollama cloud
// route), whose Activate consumer deliberately supplies no name, and the vendor
// credential file for the Claude subscription route. A valid nonempty name
// selects the explicit environment source that reads exactly that one variable
// and nothing else. No policy falls back to another, and no route infers an
// account, payer or credential from a different route's enrollment.
func enrollmentRouteForRequest(r seam.ProviderEnrollment) (enrollmentRoute, bool) {
	route, ok := enrollmentRouteFor(r.RouteTypeID, r.CredentialSourceKind)
	if !ok || r.EnvironmentName == "" {
		return route, ok
	}
	if r.CredentialSourceKind != "" {
		// A named source kind and a named variable are two different selections of
		// one route's credential. This does not silently prefer either: the request
		// keeps the kind it named, and ValidateProviderEnrollment refuses the
		// variable against that policy with enrollment_source_invalid.
		return route, true
	}
	switch route.descriptor.ID {
	case providerconfig.RouteTypeGeminiAPIGenerateContent:
		route.sourceKind = credentialsource.GeminiAPIKeySource
	case providerconfig.RouteTypeAnthropicAPIMessages:
		route.sourceKind = credentialsource.AnthropicAPIKeySource
	case providerconfig.RouteTypeOpenAIAPIHTTP:
		route.sourceKind = credentialsource.OpenAIAPIKeySource
	case providerconfig.RouteTypeOllamaSubscriptionCloudHTTP:
		// A named variable selects the Ollama cloud env source, never the protected
		// material the pasted-key Activate stored for this route.
		route.sourceKind = credentialsource.OllamaCloudKeySource
	case providerconfig.RouteTypeAnthropicSubscriptionMessages:
		// A named variable holds a long-lived subscription token instead of the
		// Claude CLI credential file. The route, class and payer lane are unchanged.
		route.sourceKind = credentialsource.AnthropicSubscriptionTokenSource
		route.fileSource = false
		return route, true
	default:
		// Local, relay and native routes accept no variable and are refused by
		// validation rather than re-policed here.
		return route, ok
	}
	route.protectedAPI = false
	return route, true
}

// enrollmentFixedOrigin is the exact endpoint admitted for a route, shared by
// every source policy on that route. Naming an environment variable never
// widens or moves a route's origin.
func enrollmentFixedOrigin(route enrollmentRoute) string {
	switch route.descriptor.ID {
	case providerconfig.RouteTypeAnthropicSubscriptionMessages, providerconfig.RouteTypeAnthropicAPIMessages:
		return "https://api.anthropic.com"
	case providerconfig.RouteTypeOpenAISubscriptionAppServer:
		return "https://api.openai.com/v1"
	case providerconfig.RouteTypeOpenAIAPIHTTP, providerconfig.RouteTypeOpenAISubscriptionResponses:
		return "https://api.openai.com"
	case providerconfig.RouteTypeGeminiAPIGenerateContent:
		return "https://generativelanguage.googleapis.com"
	case providerconfig.RouteTypeOllamaSubscriptionCloudHTTP:
		return "https://ollama.com"
	default:
		return ""
	}
}

func canonicalEnrollmentRouteID(id string) (string, bool) {
	switch id {
	case providerconfig.RouteTypeAnthropicSubscriptionMessages, "anthropic.subscription.messages":
		return providerconfig.RouteTypeAnthropicSubscriptionMessages, true
	case providerconfig.RouteTypeAnthropicAPIMessages, "anthropic.api.messages":
		return providerconfig.RouteTypeAnthropicAPIMessages, true
	case providerconfig.RouteTypeOpenAISubscriptionResponses, "openai.subscription.responses":
		return providerconfig.RouteTypeOpenAISubscriptionResponses, true
	case providerconfig.RouteTypeOpenAISubscriptionAppServer, "openai.subscription.app-server":
		return providerconfig.RouteTypeOpenAISubscriptionAppServer, true
	case providerconfig.RouteTypeOpenAIAPIHTTP, "openai.api.http":
		return providerconfig.RouteTypeOpenAIAPIHTTP, true
	case providerconfig.RouteTypeOpenAICompatHTTP, "openai.compat.http":
		return providerconfig.RouteTypeOpenAICompatHTTP, true
	case providerconfig.RouteTypeGeminiAPIGenerateContent, "gemini.api.generate-content":
		return providerconfig.RouteTypeGeminiAPIGenerateContent, true
	case providerconfig.RouteTypeOllamaLocalProxy, "ollama.local.proxy":
		return providerconfig.RouteTypeOllamaLocalProxy, true
	case providerconfig.RouteTypeOllamaSubscriptionCloudHTTP, "ollama.subscription.cloud-http":
		return providerconfig.RouteTypeOllamaSubscriptionCloudHTTP, true
	case providerconfig.RouteTypeOllamaSubscriptionLocalRelay, "ollama.subscription.local-relay":
		return providerconfig.RouteTypeOllamaSubscriptionLocalRelay, true
	default:
		return "", false
	}
}

func enrollmentRouteLabel(r enrollmentRoute) string {
	if r.descriptor.VendorID == "" {
		return fmt.Sprintf("route:%s", r.descriptor.ID)
	}
	return r.descriptor.VendorID
}
