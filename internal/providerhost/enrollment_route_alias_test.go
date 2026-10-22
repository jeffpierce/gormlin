package providerhost

import (
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEnrollmentRouteAliasesCanonicalizeBeforePlan(t *testing.T) {
	cases := []struct {
		alias, canonical, baseURL, environment string
		local                                  bool
	}{
		{"gemini.api.generate-content", providerconfig.RouteTypeGeminiAPIGenerateContent, "https://generativelanguage.googleapis.com", "GEMINI_API_KEY", false},
		{"ollama.local.proxy", providerconfig.RouteTypeOllamaLocalProxy, "http://127.0.0.1:11435", "", true},
		{"ollama.subscription.cloud-http", providerconfig.RouteTypeOllamaSubscriptionCloudHTTP, "https://ollama.com", "OLLAMA_API_KEY", false},
	}
	for i, tc := range cases {
		req := seam.ProviderEnrollment{CommandID: seam.OpaqueID("cmd" + string(rune('a'+i))), ExpectedRevision: 1,
			RouteTypeID: tc.alias, AccountID: "account" + string(rune('a'+i)), AccountLabel: "Account", AccountPurpose: "testing",
			BillingLaneID: "lane" + string(rune('a'+i)), BillingLaneLabel: "Lane", RouteInstanceID: "route" + string(rune('a'+i)), RouteLabel: "Route",
			CredentialSourceID: "source" + string(rune('a'+i)), CredentialReferenceID: "reference" + string(rune('a'+i)), BaseURL: tc.baseURL,
			EnvironmentName: tc.environment, LocalOnly: tc.local, ModelBindingID: "binding" + string(rune('a'+i)), VendorModelID: "model", BindingLabel: "Binding"}
		if err := ValidateProviderEnrollment(req); err != nil {
			t.Fatalf("%s validation: %v", tc.alias, err)
		}
		canonicalRequest := req
		canonicalRequest.RouteTypeID = tc.canonical
		if err := ValidateProviderEnrollment(canonicalRequest); err != nil {
			t.Fatalf("%s canonical validation: %v", tc.canonical, err)
		}
		route, ok := enrollmentRouteForRequest(req)
		if !ok || route.descriptor.ID != tc.canonical {
			t.Fatalf("%s did not resolve to %s", tc.alias, tc.canonical)
		}
		desired := providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}
		if err := appendEnrollmentEntities(&desired, route, req); err != nil {
			t.Fatalf("%s append: %v", tc.alias, err)
		}
		if got := desired.Routes[0].TypeID; got != tc.canonical {
			t.Fatalf("%s route type %q, want %q", tc.alias, got, tc.canonical)
		}
		plan, err := enrollmentActivationPlan(desired, route, req, req.CommandID)
		if err != nil {
			t.Fatalf("%s plan: %v", tc.alias, err)
		}
		if got := string(plan.Target.RouteTypeID); got != tc.canonical || plan.Register.Grants[0].RouteTypeID != tc.canonical {
			t.Fatalf("%s plan route type was not canonicalized", tc.alias)
		}
	}
}

// enrollmentPolicyCase states the exact source policy each route must select
// for an empty and for a named environment variable. An empty kind means the
// request is refused outright rather than resolved to some other source.
type enrollmentPolicyCase struct {
	route, baseURL          string
	local                   bool
	mode                    seam.ExecutionMode
	emptyKind, emptyLocator string
	namedKind, namedLocator string
}

func enrollmentPolicyCases() []enrollmentPolicyCase {
	return []enrollmentPolicyCase{
		{route: "gemini.api.generate-content", baseURL: "https://generativelanguage.googleapis.com",
			emptyKind: "gemini.protected-api-key.v1", emptyLocator: "protected_material",
			namedKind: "gemini.explicit-env-key.v1", namedLocator: "environment"},
		{route: "anthropic.api.messages", baseURL: "https://api.anthropic.com",
			emptyKind: "anthropic.protected-api-key.v1", emptyLocator: "protected_material",
			namedKind: "anthropic.explicit-env-key.v1", namedLocator: "environment"},
		{route: "openai.api.http", baseURL: "https://api.openai.com",
			emptyKind: "openai.protected-api-key.v1", emptyLocator: "protected_material",
			namedKind: "openai.explicit-env-key.v1", namedLocator: "environment"},
		{route: "anthropic.subscription.messages", baseURL: "https://api.anthropic.com",
			emptyKind: "anthropic.vendor-oauth-observer.v1", emptyLocator: "file",
			namedKind: "anthropic.explicit-env-oauth-token.v1", namedLocator: "environment"},
		{route: "openai.subscription.app-server", baseURL: "https://api.openai.com/v1", mode: seam.ExecutionModeNativeAgent,
			emptyKind: "codex.chatgpt-captured-observer.v1", emptyLocator: "file"},
		{route: "ollama.local.proxy", baseURL: "http://127.0.0.1:11434", local: true,
			emptyKind: "ollama.local-endpoint-policy.v1", emptyLocator: "endpoint"},
		{route: "ollama.subscription.local-relay", baseURL: "http://localhost:11434",
			emptyKind: "ollama.local-account-observer.v1", emptyLocator: "endpoint"},
		{route: "ollama.subscription.cloud-http", baseURL: "https://ollama.com",
			emptyKind: "ollama.protected-api-key.v1", emptyLocator: "protected_material",
			namedKind: "ollama.explicit-env-key.v1", namedLocator: "environment"},
	}
}

func enrollmentPolicyRequest(tc enrollmentPolicyCase, environment string) seam.ProviderEnrollment {
	id := tc.route + "|" + environment
	return seam.ProviderEnrollment{CommandID: seam.OpaqueID("cmd-" + id), ExpectedRevision: 1, RouteTypeID: tc.route,
		ExecutionMode: tc.mode, AccountID: "account-" + id, AccountLabel: "Account", AccountPurpose: "testing",
		BillingLaneID: "lane-" + id, BillingLaneLabel: "Lane", RouteInstanceID: "route-" + id, RouteLabel: "Route",
		CredentialSourceID: "source-" + id, CredentialReferenceID: "reference-" + id, BaseURL: tc.baseURL,
		EnvironmentName: environment, LocalOnly: tc.local, ModelBindingID: "binding-" + id,
		VendorModelID: "model", BindingLabel: "Binding"}
}

// TestEnrollmentSourcePolicyCoversEveryRouteAndEnvironmentName asserts the exact
// kind and locator each route selects for both source policies, so a named
// variable can never reach protected material or the vendor credential file and
// an empty name can never reach an environment source.
func TestEnrollmentSourcePolicyCoversEveryRouteAndEnvironmentName(t *testing.T) {
	fileLocator := filepath.Join(t.TempDir(), "credentials.json")
	for _, tc := range enrollmentPolicyCases() {
		for _, named := range []bool{false, true} {
			environment, wantKind, wantLocator := "", tc.emptyKind, tc.emptyLocator
			if named {
				environment, wantKind, wantLocator = "GORMLIN_TEST_PROVIDER_VARIABLE", tc.namedKind, tc.namedLocator
			}
			request := enrollmentPolicyRequest(tc, environment)
			err := ValidateProviderEnrollment(request)
			if wantKind == "" {
				if err == nil {
					t.Fatalf("%s with environment %q was admitted; no source policy exists for it", tc.route, environment)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s with environment %q validation: %v", tc.route, environment, err)
			}
			route, ok := enrollmentRouteForRequest(request)
			if !ok || route.sourceKind != wantKind {
				t.Fatalf("%s with environment %q selected %q, want %q", tc.route, environment, route.sourceKind, wantKind)
			}
			plan, err := enrollmentActivationPlan(providerconfig.Desired{}, route, request, request.CommandID, fileLocator)
			if err != nil || plan.Enroll == nil || plan.Enroll.Kind != wantKind || plan.Enroll.Locator.Kind != wantLocator {
				t.Fatalf("%s with environment %q planned %+v (err %v), want kind %q locator %q", tc.route, environment, plan.Enroll, err, wantKind, wantLocator)
			}
			switch wantLocator {
			case "environment":
				if plan.Enroll.Locator.EnvName != environment || plan.Enroll.Locator.Path != "" {
					t.Fatalf("%s did not carry only the named variable: %+v", tc.route, plan.Enroll.Locator)
				}
			case "protected_material":
				if plan.Enroll.Locator.Path != request.CredentialSourceID || plan.Enroll.Locator.EnvName != "" {
					t.Fatalf("%s protected locator drifted: %+v", tc.route, plan.Enroll.Locator)
				}
			case "file":
				if plan.Enroll.Locator.Path != fileLocator || plan.Enroll.Locator.EnvName != "" {
					t.Fatalf("%s file locator drifted: %+v", tc.route, plan.Enroll.Locator)
				}
			case "endpoint":
				if plan.Enroll.Locator.Path != request.BaseURL || plan.Enroll.Locator.EnvName != "" {
					t.Fatalf("%s endpoint locator drifted: %+v", tc.route, plan.Enroll.Locator)
				}
			}
		}
	}
}

// TestEnrollmentRefusesInvalidEnvironmentNames proves an unusable name is a
// refusal, never a silent fall back to the route's default source policy.
func TestEnrollmentRefusesInvalidEnvironmentNames(t *testing.T) {
	for _, tc := range enrollmentPolicyCases() {
		if tc.namedKind == "" {
			continue
		}
		for _, environment := range []string{"1LEADING_DIGIT", "HAS SPACE", "HAS-DASH", "HAS=EQUALS", "HAS.DOT"} {
			request := enrollmentPolicyRequest(tc, environment)
			if err := ValidateProviderEnrollment(request); err == nil {
				t.Fatalf("%s admitted invalid environment name %q", tc.route, environment)
			}
			route, ok := enrollmentRouteForRequest(request)
			if !ok || route.sourceKind != tc.namedKind {
				t.Fatalf("%s with invalid name %q resolved to %q; a refused name must not reselect the default source", tc.route, environment, route.sourceKind)
			}
		}
	}
}

func TestGeminiEnrollmentSourceFollowsExactRequestPolicy(t *testing.T) {
	base := seam.ProviderEnrollment{CommandID: "cmd-gemini-policy", ExpectedRevision: 1,
		RouteTypeID: "gemini.api.generate-content", AccountID: "account-gemini-policy", AccountLabel: "Account", AccountPurpose: "testing",
		BillingLaneID: "lane-gemini-policy", BillingLaneLabel: "Lane", RouteInstanceID: "route-gemini-policy", RouteLabel: "Route",
		CredentialSourceID: "source-gemini-policy", CredentialReferenceID: "reference-gemini-policy", BaseURL: "https://generativelanguage.googleapis.com",
		LocalOnly: false, ModelBindingID: "binding-gemini-policy", VendorModelID: "model", BindingLabel: "Binding"}
	if err := ValidateProviderEnrollment(base); err != nil {
		t.Fatalf("protected Gemini enrollment validation: %v", err)
	}
	protected, ok := enrollmentRouteForRequest(base)
	if !ok || !protected.protectedAPI || protected.sourceKind != "gemini.protected-api-key.v1" {
		t.Fatalf("blank environment did not retain protected Gemini source: %+v, %v", protected, ok)
	}
	protectedPlan, err := enrollmentActivationPlan(providerconfig.Desired{}, protected, base, base.CommandID)
	if err != nil || protectedPlan.Enroll == nil || protectedPlan.Enroll.Kind != "gemini.protected-api-key.v1" || protectedPlan.Enroll.Locator.Kind != "protected_material" || protectedPlan.Enroll.Locator.Path != string(base.CredentialSourceID) {
		t.Fatalf("blank environment plan drifted from protected source: %+v, %v", protectedPlan.Enroll, err)
	}
	explicit := base
	explicit.EnvironmentName = "GEMINI_API_KEY"
	env, ok := enrollmentRouteForRequest(explicit)
	if !ok || env.protectedAPI || env.sourceKind != "gemini.explicit-env-key.v1" {
		t.Fatalf("explicit environment did not select env Gemini source: %+v, %v", env, ok)
	}
	if err := ValidateProviderEnrollment(explicit); err != nil {
		t.Fatalf("explicit Gemini enrollment validation: %v", err)
	}
	envPlan, err := enrollmentActivationPlan(providerconfig.Desired{}, env, explicit, explicit.CommandID)
	if err != nil || envPlan.Enroll == nil || envPlan.Enroll.Kind != "gemini.explicit-env-key.v1" || envPlan.Enroll.Locator.Kind != "environment" || envPlan.Enroll.Locator.EnvName != explicit.EnvironmentName {
		t.Fatalf("explicit environment plan drifted from named source: %+v, %v", envPlan.Enroll, err)
	}
}
