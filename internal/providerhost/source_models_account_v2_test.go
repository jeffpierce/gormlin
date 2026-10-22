package providerhost

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type modelStatusFailure int

func (e modelStatusFailure) Error() string { return "provider status" }
func (e modelStatusFailure) Status() int   { return int(e) }

func TestZeroBindingAccountRouteResolvesWithoutSeedModel(t *testing.T) {
	desired := graph(providerconfig.RouteTypeOpenAIAPIHTTP, "https://api.openai.com")
	desired.Bindings = nil
	resolved, err := resolveAccountRoute(desired, map[string]int{"route-1": 4}, 9, "acct-1")
	if err != nil {
		t.Fatal(err)
	}
	if resolved.AccountID != "acct-1" || resolved.RouteInstanceID != "route-1" ||
		resolved.RouteGeneration != 4 || resolved.ConfigRevision != 9 ||
		resolved.CredentialReferenceID != "cred-1" {
		t.Fatalf("zero-binding route lost its coordinates: %+v", resolved)
	}
}

func TestMultirouteDiscoveryRequiresExactSelection(t *testing.T) {
	desired := graph(providerconfig.RouteTypeOpenAIAPIHTTP, "https://api.openai.com")
	desired.Bindings = nil
	second := desired.Routes[0]
	second.ID = "route-2"
	desired.Routes = append(desired.Routes, second)
	generations := map[string]int{"route-1": 3, "route-2": 7}
	_, err := resolveAccountRoute(desired, generations, 11, "acct-1")
	var refusal *accountRouteError
	if !errors.As(err, &refusal) || refusal.detail != "account_route_ambiguous" {
		t.Fatalf("ambiguous route was selected: %v", err)
	}
	selected, err := resolveAccountRouteSelected(desired, generations, 11, "acct-1", "route-2")
	if err != nil || selected.RouteInstanceID != "route-2" || selected.RouteGeneration != 7 {
		t.Fatalf("exact route was not selected: %+v, %v", selected, err)
	}
	_, err = resolveAccountRouteSelected(desired, generations, 11, "acct-1", "route-other")
	if !errors.As(err, &refusal) || refusal.detail != "account_route_absent" {
		t.Fatalf("unknown route was substituted: %v", err)
	}
}

func TestSourceModelsAccountRouteWireExcludesDiscoveryForm(t *testing.T) {
	valid := seam.SourceModelsRequest{PrincipalID: "p1", CommandID: "c1", AccountID: "acct-1", RouteInstanceID: "route-2"}
	if !valid.ValidForm() {
		t.Fatal("explicit account route was rejected")
	}
	valid.SourceID = "discovered:other"
	if valid.ValidForm() {
		t.Fatal("mixed discovery and account routes were admitted")
	}
	valid = seam.SourceModelsRequest{PrincipalID: "p1", CommandID: "c1", SourceID: "discovered:one",
		Provider: seam.CredentialSourceProvider("openai"), Kind: seam.CredentialSourceKind("environment"), RouteInstanceID: "route-2"}
	if valid.ValidForm() {
		t.Fatal("route ID leaked into discovered-source form")
	}
}

func TestModelListingDistinguishesAuthRefusalFromOutage(t *testing.T) {
	if got := sourceModelsCause(context.Background(), modelStatusFailure(401)); got != seam.SourceModelsCauseCredentialRejected {
		t.Fatalf("HTTP 401 mapped to %s", got)
	}
	if got := sourceModelsCause(context.Background(), modelStatusFailure(503)); got != seam.SourceModelsCauseProviderUnavailable {
		t.Fatalf("HTTP 503 mapped to %s", got)
	}
}
