package providerhost

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func compatEnrollment(t *testing.T, connect *seam.CompatConnect) seam.ProviderRouteEnrollment {
	t.Helper()
	settings, err := compatConnectSettings(connect)
	if err != nil {
		t.Fatalf("compatConnectSettings: %v", err)
	}
	return seam.ProviderRouteEnrollment{CommandID: "cmd-1", RouteTypeID: providerconfig.RouteTypeOpenAICompatHTTP,
		ExecutionMode: seam.ExecutionModeOrdinary, AccountID: "acct-1", AccountLabel: "OpenRouter", AccountPurpose: "api",
		BillingLaneID: "lane-1", BillingLaneLabel: "OpenRouter", RouteInstanceID: "route-1", RouteLabel: "OpenRouter",
		CredentialSourceID: "src-1", CredentialReferenceID: "ref-1", BaseURL: settings.BaseURL, RouteSettings: compatSettingsJSON(settings)}
}

func TestCompatEnrollmentValidation(t *testing.T) {
	good := &seam.CompatConnect{BaseURL: "https://openrouter.ai/api/v1/", HostKind: compatdialect.KindOpenRouter,
		DisplayName: "OpenRouter", PriceSource: compatdialect.PriceListing}
	r := compatEnrollment(t, good)
	if r.BaseURL != "https://openrouter.ai/api/v1" {
		t.Fatalf("base url stored as %q, want the exact path without a trailing slash", r.BaseURL)
	}
	if err := ValidateProviderRouteEnrollment(r); err != nil {
		t.Fatalf("a valid compat enrollment was refused: %v", err)
	}
	if !strings.Contains(string(r.RouteSettings), `"require_parameters":{"state":"declared","value":"true"}`) {
		t.Fatalf("the OpenRouter preset did not declare require_parameters: %s", r.RouteSettings)
	}

	envNamed := r
	envNamed.EnvironmentName = "OPENROUTER_API_KEY"
	if ValidateProviderRouteEnrollment(envNamed) == nil {
		t.Fatal("a compat route accepted an environment variable; only a pasted key exists for it")
	}
	disagree := r
	disagree.BaseURL = "https://evil.example/v1"
	if ValidateProviderRouteEnrollment(disagree) == nil {
		t.Fatal("the stored settings and the enrolled base URL disagreed and were accepted")
	}
	missing := r
	missing.RouteSettings = nil
	if ValidateProviderRouteEnrollment(missing) == nil {
		t.Fatal("a compat route without settings was accepted")
	}
	other := r
	other.RouteTypeID = providerconfig.RouteTypeOpenAIAPIHTTP
	other.BaseURL = "https://api.openai.com"
	if ValidateProviderRouteEnrollment(other) == nil {
		t.Fatal("route settings were accepted on a route that is not the compat route")
	}
}

func TestCompatConnectRefusesPlainHTTPOffLoopbackAndBadPriceSource(t *testing.T) {
	for name, c := range map[string]*seam.CompatConnect{
		"plain http off loopback": {BaseURL: "http://example.com/v1", HostKind: compatdialect.KindCustom, DisplayName: "X", PriceSource: compatdialect.PriceUnpriced},
		"userinfo":                {BaseURL: "https://u:p@example.com/v1", HostKind: compatdialect.KindCustom, DisplayName: "X", PriceSource: compatdialect.PriceUnpriced},
		"query":                   {BaseURL: "https://example.com/v1?key=1", HostKind: compatdialect.KindCustom, DisplayName: "X", PriceSource: compatdialect.PriceUnpriced},
		"operator without prices": {BaseURL: "https://example.com/v1", HostKind: compatdialect.KindCustom, DisplayName: "X", PriceSource: compatdialect.PriceOperator},
		"unknown price source":    {BaseURL: "https://example.com/v1", HostKind: compatdialect.KindCustom, DisplayName: "X", PriceSource: "guess"},
		"unknown host kind":       {BaseURL: "https://example.com/v1", HostKind: "mystery", DisplayName: "X", PriceSource: compatdialect.PriceUnpriced},
	} {
		if _, err := compatConnectSettings(c); err == nil {
			t.Errorf("%s: registration was accepted", name)
		}
	}
	local := &seam.CompatConnect{BaseURL: "http://127.0.0.1:1234/v1", HostKind: compatdialect.KindCustom, DisplayName: "LM Studio", PriceSource: compatdialect.PriceUnpriced}
	if _, err := compatConnectSettings(local); err != nil {
		t.Errorf("loopback http was refused: %v", err)
	}
}

// The enrolled graph for a compat account is a valid provider graph: route
// settings validate, the credential class is registered, the payer lane is the
// route type's metered lane and the stored key source is the protected kind.
func TestCompatEnrollmentBuildsValidGraphWithMeteredLane(t *testing.T) {
	r := compatEnrollment(t, &seam.CompatConnect{BaseURL: "https://api.fireworks.ai/inference/v1", HostKind: compatdialect.KindFireworks,
		DisplayName: "Fireworks", PriceSource: compatdialect.PriceOperator, OperatorInputPerMillion: "0.90", OperatorOutputPerMillion: "0.90"})
	if err := ValidateProviderRouteEnrollment(r); err != nil {
		t.Fatal(err)
	}
	route, ok := enrollmentRouteForRequest(routeEnrollmentLegacy(r))
	if !ok || !route.protectedAPI || route.sourceKind != "openai-compat.protected-api-key.v1" {
		t.Fatalf("compat route resolved source policy %+v ok=%v", route, ok)
	}
	desired := providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}
	if err := appendRouteEnrollmentEntities(&desired, route, routeEnrollmentLegacy(r)); err != nil {
		t.Fatal(err)
	}
	if report := desired.Validate(providerconfig.DefaultRegistry()); !report.Valid() {
		t.Fatalf("compat graph invalid: errors=%+v holds=%+v", report.Errors, report.Holds)
	}
	if len(desired.BillingLanes) != 1 || desired.BillingLanes[0].IntendedClass != providerconfig.BillingMeteredAPI {
		t.Fatalf("compat payer lane = %+v, want metered-api", desired.BillingLanes)
	}
	if desired.Vendors[0].ID != providerconfig.VendorOpenAICompat {
		t.Fatalf("vendor = %q", desired.Vendors[0].ID)
	}
	if string(desired.Routes[0].Settings) != string(r.RouteSettings) {
		t.Fatal("the route stored settings other than the validated record")
	}
}
