package providerhost

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestClaudeSubscriptionEnrollmentRechecksOAuthRecordShape(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claude.json")
	snapshot := config.Snapshot{Config: config.Config{ClaudeCredentialsPath: path}}
	request := seam.ProviderRouteEnrollment{RouteTypeID: providerconfig.RouteTypeAnthropicSubscriptionMessages}
	if err := os.WriteFile(path, []byte(`{"claudeAiOauth":{"accessToken":"fixture"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyClaudeOAuthEnrollmentSource(context.Background(), snapshot, request); err != nil {
		t.Fatalf("readable OAuth record rejected: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"apiKey":"fixture"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyClaudeOAuthEnrollmentSource(context.Background(), snapshot, request); err == nil {
		t.Fatal("API-key-only record created a Claude subscription candidate")
	}
	if err := os.WriteFile(path, []byte(`{"claudeAiOauth":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyClaudeOAuthEnrollmentSource(context.Background(), snapshot, request); err == nil {
		t.Fatal("malformed record created a Claude subscription candidate")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := verifyClaudeOAuthEnrollmentSource(context.Background(), snapshot, request); err == nil {
		t.Fatal("missing configured record created a Claude subscription candidate")
	}
}

func TestRouteEnrollmentNeedsNoModelAndCreatesNoBinding(t *testing.T) {
	request := seam.ProviderRouteEnrollment{CommandID: "cmd-route-v2", ExpectedRevision: 1,
		RouteTypeID: providerconfig.RouteTypeAnthropicSubscriptionMessages,
		AccountID:   "account-route-v2", AccountLabel: "Account", AccountPurpose: "testing",
		BillingLaneID: "lane-route-v2", BillingLaneLabel: "Lane", RouteInstanceID: "route-v2", RouteLabel: "Route",
		CredentialSourceID: "source-route-v2", CredentialReferenceID: "reference-route-v2", BaseURL: "https://api.anthropic.com"}
	if err := ValidateProviderRouteEnrollment(request); err != nil {
		t.Fatalf("model-free route enrollment rejected: %v", err)
	}
	routeInfo, ok := enrollmentRouteForRequest(routeEnrollmentLegacy(request))
	if !ok {
		t.Fatal("route descriptor not resolved")
	}
	desired := providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}
	if err := appendRouteEnrollmentEntities(&desired, routeInfo, routeEnrollmentLegacy(request)); err != nil {
		t.Fatalf("route graph construction failed: %v", err)
	}
	if len(desired.Bindings) != 0 || len(desired.DisplayOrder) != 0 {
		t.Fatalf("route enrollment synthesized model state: bindings=%d order=%d", len(desired.Bindings), len(desired.DisplayOrder))
	}
	if len(desired.Routes) != 1 || desired.Routes[0].BillingLaneID != request.BillingLaneID || len(desired.Routes[0].Modes) != 1 || desired.Routes[0].Modes[0] != seam.ExecutionModeOrdinary {
		t.Fatalf("explicit route payer/mode missing: %+v", desired.Routes)
	}
	if report := desired.Validate(providerconfig.DefaultRegistry()); !report.Valid() {
		t.Fatalf("zero-model route graph invalid: errors=%+v holds=%+v", report.Errors, report.Holds)
	}
}

func TestAppliedRouteEnrollmentReadbackKeepsIdentityWithoutActiveResource(t *testing.T) {
	request := seam.ProviderRouteEnrollment{RouteTypeID: providerconfig.RouteTypeOpenAIAPIHTTP, ExecutionMode: seam.ExecutionModeOrdinary, AccountID: "account", BillingLaneID: "payer", RouteInstanceID: "route", CredentialSourceID: "source", CredentialReferenceID: "credential"}
	topology := seam.ProviderTopology{ConfigRevision: 4, RuntimeRevision: 4, RuntimeState: seam.TopologyStateActive,
		Credentials: []seam.ProviderTopologyCredential{{ID: "credential", AccountID: "account", SourceID: "source", Enabled: true}},
		Routes:      []seam.ProviderTopologyRoute{{ID: "route", TypeID: providerconfig.RouteTypeOpenAIAPIHTTP, AccountID: "account", CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, Enabled: true, Availability: "unavailable"}}}
	if !routeEnrollmentReadbackMatches(topology, request, 4) {
		t.Fatal("known applied unavailable route identity was rejected")
	}
	topology.Credentials[0].SourceID = "other-source"
	if routeEnrollmentReadbackMatches(topology, request, 4) {
		t.Fatal("different source passed exact readback")
	}
	topology.Credentials[0].SourceID = "source"
	topology.Routes[0].BillingLaneID = "other-payer"
	if routeEnrollmentReadbackMatches(topology, request, 4) {
		t.Fatal("different payer passed exact readback")
	}
}

func TestModelFreeRouteRemainsInCredentialPlans(t *testing.T) {
	request := seam.ProviderRouteEnrollment{CommandID: "route-plan", ExpectedRevision: 1,
		RouteTypeID: providerconfig.RouteTypeOpenAIAPIHTTP,
		AccountID:   "account", AccountLabel: "Account", AccountPurpose: "testing",
		BillingLaneID: "payer", BillingLaneLabel: "Payer", RouteInstanceID: "route", RouteLabel: "Route",
		CredentialSourceID: "source", CredentialReferenceID: "credential", BaseURL: "https://api.openai.com"}
	route, ok := enrollmentRouteForRequest(routeEnrollmentLegacy(request))
	if !ok {
		t.Fatal("OpenAI route unavailable")
	}
	desired := providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}
	if err := appendRouteEnrollmentEntities(&desired, route, routeEnrollmentLegacy(request)); err != nil {
		t.Fatal(err)
	}
	active, err := activeRouteModes(desired, map[string]int{"route": 1})
	if err != nil || !active["route\x00ordinary"] {
		t.Fatalf("model-free route omitted from active modes: active=%v err=%v", active, err)
	}
	targets, bindings, err := metadataTargets(desired, map[string]int{"route": 1})
	if err != nil || len(targets) != 1 || len(bindings) != 0 {
		t.Fatalf("model-free route omitted from credential metadata: targets=%v bindings=%v err=%v", targets, bindings, err)
	}
	if targets[0].ReferenceID != "credential" || targets[0].SourceID != "source" || targets[0].RouteInstanceID != "route" {
		t.Fatalf("model-free route metadata has wrong identity: %+v", targets[0])
	}
}
