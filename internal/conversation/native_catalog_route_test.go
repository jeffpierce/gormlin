package conversation

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func catalogRouteChoice() seam.RouteModelCoordinate {
	return seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER",
		RouteGeneration: 5, CredentialReference: "credential", CredentialGeneration: 3,
		ConfigurationRevision: 9, BillingLaneID: "payer", VendorModelID: "gpt-6-sol",
		ExecutionMode: seam.ExecutionModeNativeAgent, ObservationID: "observation",
	}, ObservationAt: time.Now().UTC()}
}

func TestNativeCatalogSnapshotStillPinsTargetAndToolCatalog(t *testing.T) {
	base := catalogRouteChoice()
	snapshot := seam.NativeCatalogSnapshot{ConfigRevision: 9, Binding: base.BindingProjection(), RouteModel: base,
		NativeHome: seam.NativeHomeAffinity{LayoutVersion: 2, HomeID: "home-a", AccountID: "account", Namespace: seam.CodexSubjectNamespace},
		Tools:      seam.ToolCatalogFingerprint{Digest: "tools-v1", Count: 4}}
	cases := map[string]func(*seam.NativeCatalogSnapshot){
		"config":                   func(s *seam.NativeCatalogSnapshot) { s.ConfigRevision++ },
		"binding_route_generation": func(s *seam.NativeCatalogSnapshot) { s.Binding.RouteGeneration++ },
		"native_home":              func(s *seam.NativeCatalogSnapshot) { s.NativeHome.HomeID = "home-b" },
		"tools":                    func(s *seam.NativeCatalogSnapshot) { s.Tools.Digest = "tools-v2" },
		"account":                  func(s *seam.NativeCatalogSnapshot) { s.RouteModel.AccountID = "other-account" },
		"route":                    func(s *seam.NativeCatalogSnapshot) { s.RouteModel.RouteInstanceID = "other-route" },
		"model":                    func(s *seam.NativeCatalogSnapshot) { s.RouteModel.VendorModelID = "other-model" },
		"route_generation":         func(s *seam.NativeCatalogSnapshot) { s.RouteModel.RouteGeneration++ },
		"credential_reference":     func(s *seam.NativeCatalogSnapshot) { s.RouteModel.CredentialReference = "other-credential" },
		"credential_generation":    func(s *seam.NativeCatalogSnapshot) { s.RouteModel.CredentialGeneration++ },
		"mode":                     func(s *seam.NativeCatalogSnapshot) { s.RouteModel.ExecutionMode = seam.ExecutionModeOrdinary },
		"payer":                    func(s *seam.NativeCatalogSnapshot) { s.RouteModel.BillingLaneID = "other-payer" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			changed := snapshot
			mutate(&changed)
			if sameNativeCatalogSnapshot(snapshot, changed) {
				t.Fatal("changed frozen native target or tools were treated as observation metadata")
			}
		})
	}
}

func TestLegacyNativeCatalogJSONDoesNotGainRouteModel(t *testing.T) {
	raw, err := json.Marshal(seam.NativeCatalogSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "route_model") {
		t.Fatalf("legacy snapshot wire changed: %s", raw)
	}
}
