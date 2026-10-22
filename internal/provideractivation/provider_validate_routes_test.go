package provideractivation

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestExpectedPreparedRoutesIncludesCredentialWithoutModelBinding(t *testing.T) {
	desired := providerconfig.Desired{
		Credentials: []providerconfig.CredentialReference{{ID: "credential", AccountID: "account", Enabled: true,
			Uses: []providerconfig.CredentialUse{{RouteID: "route", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, ExpectedCredentialClass: "openai-api-key"}}}},
		Routes: []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: providerconfig.RouteTypeOpenAIAPIHTTP,
			CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, Enabled: true}},
	}
	references, routes, err := expectedPreparedRoutes(desired, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(references) != 1 || len(routes["credential"]) != 1 {
		t.Fatalf("model-free route lost its prepared credential: references=%d routes=%d", len(references), len(routes["credential"]))
	}
	target := routes["credential"][0]
	if target.id != "route" || target.typeID != providerconfig.RouteTypeOpenAIAPIHTTP || target.mode != seam.ExecutionModeOrdinary || target.class != "openai-api-key" {
		t.Fatalf("prepared route target changed: %+v", target)
	}
	desired.Credentials[0].Uses[0].ExpectedCredentialClass = ""
	if _, _, err := expectedPreparedRoutes(desired, nil); err == nil {
		t.Fatal("route without a credential class grant was accepted")
	}
}

func TestExpectedPreparedRoutesUsesProjectedModeForBoundRoute(t *testing.T) {
	desired := providerconfig.Desired{
		Credentials: []providerconfig.CredentialReference{{ID: "credential", AccountID: "account", Enabled: true}},
		Routes: []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: providerconfig.RouteTypeOpenAIAPIHTTP,
			CredentialID: "credential", Enabled: true}},
	}
	projected := expectedProviderBinding{coordinate: seam.BindingCoordinate{RouteInstanceID: "route",
		RouteTypeID: providerconfig.RouteTypeOpenAIAPIHTTP, ExecutionMode: seam.ExecutionModeOrdinary},
		reference: "credential", credentialClass: "openai-api-key"}
	references, routes, err := expectedPreparedRoutes(desired, map[seam.OpaqueID]expectedProviderBinding{"binding": projected})
	if err != nil || len(references) != 1 || len(routes["credential"]) != 1 || routes["credential"][0].mode != seam.ExecutionModeOrdinary {
		t.Fatalf("bound route lost its projected mode: references=%v routes=%v err=%v", references, routes, err)
	}
}
