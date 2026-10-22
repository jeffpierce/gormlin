package providerhost

import (
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The Claude subscription route carries two credential sources that must never be
// confused: the native CLI credential file an Admin enrollment reaches by naming
// nothing, and the pasted setup-token the onboarding Activate path verified and
// stored as protected material. Binding the route to the wrong one would sign
// requests with a credential the operator did not just supply, so this covers the
// source table of contracts/catalog/provider-enrollment.v1.md directly.
func subscriptionEnrollment() seam.ProviderEnrollment {
	return seam.ProviderEnrollment{CommandID: "cmd-anthropic-named-source", ExpectedRevision: 1,
		RouteTypeID: providerconfig.RouteTypeAnthropicSubscriptionMessages,
		AccountID:   "account-anthropic-named", AccountLabel: "Account", AccountPurpose: "testing",
		BillingLaneID: "lane-anthropic-named", BillingLaneLabel: "Lane",
		RouteInstanceID: "route-anthropic-named", RouteLabel: "Route",
		CredentialSourceID: "source-anthropic-named", CredentialReferenceID: "reference-anthropic-named",
		BaseURL: "https://api.anthropic.com", ModelBindingID: "binding-anthropic-named",
		VendorModelID: "model", BindingLabel: "Binding"}
}

func TestSubscriptionBlankNameStaysCredentialFile(t *testing.T) {
	request := subscriptionEnrollment()
	if err := ValidateProviderEnrollment(request); err != nil {
		t.Fatalf("blank-name subscription enrollment validation: %v", err)
	}
	route, ok := enrollmentRouteForRequest(request)
	if !ok || !route.fileSource || route.protectedAPI || route.sourceKind != credentialsource.AnthropicVendorObserver {
		t.Fatalf("blank name did not keep the Claude CLI credential file: %+v ok=%v", route, ok)
	}
	credentialFile := filepath.Join(t.TempDir(), ".claude", ".credentials.json")
	plan, err := enrollmentActivationPlan(providerconfig.Desired{}, route, request, request.CommandID, credentialFile)
	if err != nil || plan.Enroll == nil || plan.Enroll.Kind != credentialsource.AnthropicVendorObserver ||
		plan.Enroll.Locator.Kind != "file" || plan.Enroll.Locator.Path != credentialFile {
		t.Fatalf("blank-name plan drifted off the credential file: %+v err=%v", plan.Enroll, err)
	}
}

func TestSubscriptionNamedKindSelectsProtectedToken(t *testing.T) {
	request := subscriptionEnrollment()
	request.CredentialSourceKind = credentialsource.AnthropicSubscriptionProtectedTokenSource
	if err := ValidateProviderEnrollment(request); err != nil {
		t.Fatalf("named-kind subscription enrollment validation: %v", err)
	}
	route, ok := enrollmentRouteForRequest(request)
	if !ok || !route.protectedAPI || route.fileSource ||
		route.sourceKind != credentialsource.AnthropicSubscriptionProtectedTokenSource {
		t.Fatalf("the named pasted-token kind did not select protected material: %+v ok=%v", route, ok)
	}
	if route.descriptor.ID != providerconfig.RouteTypeAnthropicSubscriptionMessages {
		t.Fatalf("named kind moved the route to %q", route.descriptor.ID)
	}
	plan, err := enrollmentActivationPlan(providerconfig.Desired{}, route, request, request.CommandID)
	want := credentialauthority.Locator{Kind: "protected_material", Path: request.CredentialSourceID}
	if err != nil || plan.Enroll == nil ||
		plan.Enroll.Kind != credentialsource.AnthropicSubscriptionProtectedTokenSource || plan.Enroll.Locator != want {
		t.Fatalf("named-kind plan drifted off the stored material: %+v err=%v", plan.Enroll, err)
	}
}

// A kind and a variable are two different selections of one route's credential.
// The request keeps the kind it named and the variable is refused, so neither
// selection can silently win.
func TestSubscriptionNamedKindRefusesEnvironmentName(t *testing.T) {
	request := subscriptionEnrollment()
	request.CredentialSourceKind = credentialsource.AnthropicSubscriptionProtectedTokenSource
	request.EnvironmentName = "ANTHROPIC_SUBSCRIPTION_TOKEN"
	route, ok := enrollmentRouteForRequest(request)
	if !ok || route.sourceKind != credentialsource.AnthropicSubscriptionProtectedTokenSource {
		t.Fatalf("a variable name reselected the source over the named kind: %+v ok=%v", route, ok)
	}
	if err := ValidateProviderEnrollment(request); err == nil {
		t.Fatal("a named kind plus a variable name was admitted; it must be refused")
	}
}

// An unregistered kind, or one registered for a different route, is refused
// rather than resolved to the route's default.
func TestUnregisteredSourceKindIsRefused(t *testing.T) {
	for _, kind := range []string{"not.a.registered.kind", credentialsource.OllamaProtectedAPIKeySource,
		credentialsource.AnthropicProtectedAPIKeySource} {
		request := subscriptionEnrollment()
		request.CredentialSourceKind = kind
		if _, ok := enrollmentRouteForRequest(request); ok {
			t.Fatalf("source kind %q resolved on the subscription route", kind)
		}
		if err := ValidateProviderEnrollment(request); err == nil {
			t.Fatalf("source kind %q was admitted on the subscription route", kind)
		}
	}
}

// Naming a route's own default kind is the same selection as naming nothing: a
// caller may always state what it means without changing the outcome.
func TestNamingTheDefaultKindIsIdempotent(t *testing.T) {
	for _, pair := range [][2]string{
		{providerconfig.RouteTypeAnthropicSubscriptionMessages, credentialsource.AnthropicVendorObserver},
		{providerconfig.RouteTypeAnthropicAPIMessages, credentialsource.AnthropicProtectedAPIKeySource},
		{providerconfig.RouteTypeOllamaSubscriptionCloudHTTP, credentialsource.OllamaProtectedAPIKeySource},
		{providerconfig.RouteTypeOllamaLocalProxy, credentialsource.OllamaLocalPolicySource},
	} {
		blank, blankOK := enrollmentRouteFor(pair[0], "")
		named, namedOK := enrollmentRouteFor(pair[0], pair[1])
		if !blankOK || !namedOK || blank.sourceKind != named.sourceKind ||
			blank.descriptor.ID != named.descriptor.ID || blank.protectedAPI != named.protectedAPI ||
			blank.fileSource != named.fileSource || blank.local != named.local ||
			blank.relay != named.relay || blank.native != named.native {
			t.Fatalf("route %q named its own default %q and changed policy: %+v vs %+v", pair[0], pair[1], blank, named)
		}
	}
}
