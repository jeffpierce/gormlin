package providerhost

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func ollamaEnrollment(routeType, account, suffix, baseURL string) seam.ProviderRouteEnrollment {
	return seam.ProviderRouteEnrollment{CommandID: seam.OpaqueID("cmd-" + suffix), ExpectedRevision: 1, RouteTypeID: routeType,
		AccountID: account, AccountLabel: "Ollama", AccountPurpose: "local",
		BillingLaneID: "lane-" + suffix, BillingLaneLabel: "Ollama " + suffix,
		RouteInstanceID: "route-" + suffix, RouteLabel: "Ollama " + suffix,
		CredentialSourceID: "source-" + suffix, CredentialReferenceID: "reference-" + suffix,
		BaseURL: baseURL, LocalOnly: routeType == providerconfig.RouteTypeOllamaLocalProxy}
}

// addOllamaRoute runs the two steps of an enrollment that build the saved graph.
func addOllamaRoute(t *testing.T, desired *providerconfig.Desired, request seam.ProviderRouteEnrollment) error {
	t.Helper()
	if err := ValidateProviderRouteEnrollment(request); err != nil {
		t.Fatalf("%s enrollment rejected: %v", request.RouteTypeID, err)
	}
	legacy := routeEnrollmentLegacy(request)
	route, ok := enrollmentRouteForRequest(legacy)
	if !ok {
		t.Fatalf("%s is not an enrollable route", request.RouteTypeID)
	}
	if err := checkEnrollmentIDs(context.Background(), *desired, legacy, joinsOllamaAccount(*desired, route, legacy)); err != nil {
		return err
	}
	return appendRouteEnrollmentEntities(desired, route, legacy)
}

// One Ollama on this computer is one account: its signed-in cloud route joins
// the account its local route made. Before 2026-11-10 the second enrollment
// was refused unless it named a second account, so the same service was
// registered twice and its models were split across two accounts.
func TestOllamaCloudRouteJoinsTheLocalOllamaAccount(t *testing.T) {
	const endpoint = "http://127.0.0.1:11434"
	desired := providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}
	if err := addOllamaRoute(t, &desired, ollamaEnrollment(providerconfig.RouteTypeOllamaLocalProxy, "account-ollama", "local", endpoint)); err != nil {
		t.Fatal(err)
	}
	if err := addOllamaRoute(t, &desired, ollamaEnrollment(providerconfig.RouteTypeOllamaSubscriptionLocalRelay, "account-ollama", "cloud", endpoint)); err != nil {
		t.Fatalf("the cloud route did not join the local account: %v", err)
	}
	if len(desired.Accounts) != 1 || len(desired.Routes) != 2 || len(desired.BillingLanes) != 2 || len(desired.Credentials) != 2 {
		t.Fatalf("accounts=%d routes=%d lanes=%d credentials=%d", len(desired.Accounts), len(desired.Routes), len(desired.BillingLanes), len(desired.Credentials))
	}
	// Cloud use keeps its own payer: the two routes never share a billing lane.
	if desired.Routes[0].BillingLaneID == desired.Routes[1].BillingLaneID || desired.Routes[1].AccountID != "account-ollama" {
		t.Fatalf("routes = %+v", desired.Routes)
	}
	if report := desired.Validate(providerconfig.DefaultRegistry()); !report.Valid() {
		t.Fatalf("one account with both routes is invalid: errors=%+v holds=%+v", report.Errors, report.Holds)
	}
	if name := providerconfig.AccountShortnames(desired)["account-ollama"]; name != "Ollama" {
		t.Fatalf("shortname = %q", name)
	}

	// The other order: an account made with only the cloud route (the old "Ollama Cloud (signed in)"
	// choice) gains the local route.
	cloudFirst := providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}
	if err := addOllamaRoute(t, &cloudFirst, ollamaEnrollment(providerconfig.RouteTypeOllamaSubscriptionLocalRelay, "account-cloud-first", "cloud", endpoint)); err != nil {
		t.Fatal(err)
	}
	if err := addOllamaRoute(t, &cloudFirst, ollamaEnrollment(providerconfig.RouteTypeOllamaLocalProxy, "account-cloud-first", "local", endpoint)); err != nil {
		t.Fatalf("the local route did not join the cloud-only account: %v", err)
	}
	if len(cloudFirst.Accounts) != 1 || len(cloudFirst.Routes) != 2 || !cloudFirst.Validate(providerconfig.DefaultRegistry()).Valid() ||
		providerconfig.AccountShortnames(cloudFirst)["account-cloud-first"] != "Ollama" {
		t.Fatalf("cloud-first account: accounts=%d routes=%d shortname=%q", len(cloudFirst.Accounts), len(cloudFirst.Routes), providerconfig.AccountShortnames(cloudFirst)["account-cloud-first"])
	}

	// The same route twice, another daemon, and another vendor's account are still refused.
	for name, request := range map[string]seam.ProviderRouteEnrollment{
		"same route again": ollamaEnrollment(providerconfig.RouteTypeOllamaSubscriptionLocalRelay, "account-ollama", "again", endpoint),
		"another endpoint": ollamaEnrollment(providerconfig.RouteTypeOllamaLocalProxy, "account-ollama", "other", "http://127.0.0.1:11435"),
	} {
		if err := addOllamaRoute(t, &desired, request); err == nil {
			t.Fatalf("%s joined the account", name)
		}
	}
	other := providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}
	openai := seam.ProviderRouteEnrollment{CommandID: "cmd-openai", ExpectedRevision: 1, RouteTypeID: providerconfig.RouteTypeOpenAIAPIHTTP,
		AccountID: "account-openai", AccountLabel: "OpenAI", AccountPurpose: "API", BillingLaneID: "lane-openai", BillingLaneLabel: "OpenAI",
		RouteInstanceID: "route-openai", RouteLabel: "OpenAI", CredentialSourceID: "source-openai", CredentialReferenceID: "reference-openai",
		BaseURL: "https://api.openai.com"}
	if err := addOllamaRoute(t, &other, openai); err != nil {
		t.Fatal(err)
	}
	if err := addOllamaRoute(t, &other, ollamaEnrollment(providerconfig.RouteTypeOllamaSubscriptionLocalRelay, "account-openai", "wrong", endpoint)); err == nil {
		t.Fatal("an Ollama route joined an OpenAI account")
	}
}
