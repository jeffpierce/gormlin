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

func TestNativeCatalogRouteModelQualification(t *testing.T) {
	choice := catalogRouteChoice()
	snapshot := seam.NativeCatalogSnapshot{ConfigRevision: 9, Binding: choice.BindingProjection(), RouteModel: choice}
	query := seam.NativeCatalogQuery{RouteModel: choice.RouteModelIntent}
	if !nativeCatalogSelectionValid(query, snapshot) {
		t.Fatal("exact unbound route-model selection refused")
	}
	query.ModelBindingID = "historical-binding"
	if nativeCatalogSelectionValid(query, snapshot) {
		t.Fatal("mixed historical binding and route-model selection accepted")
	}
	query.ModelBindingID = ""
	query.RouteModel.ObservationID = "new-observation"
	if !nativeCatalogSelectionValid(query, snapshot) {
		t.Fatal("refreshed observation for the same selected target refused")
	}
	staleRuntime := query.RouteModel
	staleRuntime.RouteGeneration = 3
	staleRuntime.CredentialGeneration = 2
	staleRuntime.ConfigurationRevision = 4
	if !nativeCatalogSelectionValid(seam.NativeCatalogQuery{RouteModel: staleRuntime}, snapshot) {
		t.Fatal("old picker generations blocked the same current native target")
	}
	query.RouteModel = choice.RouteModelIntent
	legacy := seam.NativeCatalogSnapshot{ConfigRevision: 9, Binding: choice.BindingProjection()}
	legacy.Binding.ModelBindingID = "historical-binding"
	if !nativeCatalogSelectionValid(seam.NativeCatalogQuery{ModelBindingID: "historical-binding"}, legacy) {
		t.Fatal("historical binding refresh stopped qualifying")
	}
}

func TestNativeCatalogRefreshSurvivesModelObservationRefresh(t *testing.T) {
	first := catalogRouteChoice()
	first.Capabilities = &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{
		Levels: map[string]seam.ModelCapabilitySupport{"medium": {}}, Default: "medium",
	}}
	snapshotA := seam.NativeCatalogSnapshot{ConfigRevision: 9, Binding: first.BindingProjection(), RouteModel: first,
		NativeHome: seam.NativeHomeAffinity{LayoutVersion: 2, HomeID: "home-a", AccountID: "account", Namespace: seam.CodexSubjectNamespace},
		Tools:      seam.ToolCatalogFingerprint{Digest: "tools-v1", Count: 4}}

	second := first
	second.ObservationID = "observation-b"
	second.ObservationAt = first.ObservationAt.Add(time.Minute)
	second.Capabilities = &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{
		Levels: map[string]seam.ModelCapabilitySupport{"high": {Supported: boolPointer(true)}}, Default: "high",
	}}
	snapshotB := snapshotA
	snapshotB.RouteModel = second
	query := seam.NativeCatalogQuery{RouteModel: first.RouteModelIntent}

	if !nativeCatalogSelectionValid(query, snapshotB) {
		t.Fatal("new observation made the same selected model ineligible for native catalog refresh")
	}
	if !sameNativeCatalogSnapshot(snapshotA, snapshotB) {
		t.Fatal("inventory refresh changed the frozen native tool catalog snapshot")
	}
	accepted := seam.Accepted{SelectedBinding: snapshotB.Binding, SelectedRouteModel: &second,
		ProviderSnapshot: &seam.AcceptedProviderSnapshot{NativeHome: snapshotB.NativeHome}}
	if err := validateAcceptedNativeCatalogSnapshot(accepted, snapshotA); err != nil {
		t.Fatalf("accepted target with refreshed observation invalidated prepared catalog: %v", err)
	}

	fingerprintA, err := nativeCatalogFingerprint(query, snapshotA, "receipt-1", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	query.RouteModel = second.RouteModelIntent
	fingerprintB, err := nativeCatalogFingerprint(query, snapshotB, "receipt-1", "session-1")
	if err != nil || fingerprintA != fingerprintB {
		t.Fatalf("background inventory refresh changed native catalog fingerprint: equal=%t err=%v", fingerprintA == fingerprintB, err)
	}

	raw, err := json.Marshal(snapshotA)
	if err != nil {
		t.Fatal(err)
	}
	var persisted seam.NativeCatalogSnapshot
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	if !sameNativeCatalogSnapshot(snapshotA, persisted) {
		t.Fatal("JSON round trip changed value equality for a snapshot with capabilities")
	}
	ref := seam.NativeCatalogRefreshRef{CommandID: "command-1", ReceiptID: "receipt-1", SourceReceiptID: "source-1",
		SourceSessionID: "session-1", HeadID: "head-1", Generation: 2, Snapshot: snapshotA}
	refRaw, err := json.Marshal(ref)
	if err != nil {
		t.Fatal(err)
	}
	var persistedRef seam.NativeCatalogRefreshRef
	if err := json.Unmarshal(refRaw, &persistedRef); err != nil {
		t.Fatal(err)
	}
	if !sameNativeCatalogRefreshRef(ref, persistedRef) {
		t.Fatal("JSON round trip changed value equality for a refresh ref with capabilities")
	}
	ref.Snapshot = snapshotB
	if !sameNativeCatalogRefreshRef(ref, persistedRef) {
		t.Fatal("refreshable observation changed native catalog refresh identity")
	}
}

func boolPointer(value bool) *bool { return &value }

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

func TestNativeCatalogSourceKeepsSemanticTargetAcrossRuntimeRefresh(t *testing.T) {
	choice := catalogRouteChoice()
	binding := choice.BindingProjection()
	snapshot := seam.NativeCatalogSnapshot{ConfigRevision: 9, Binding: binding, RouteModel: choice}
	receipt := seam.Receipt{ActualBinding: &binding, ActualRouteModel: &choice}
	if !nativeCatalogSourceMatches(receipt, snapshot) {
		t.Fatal("same route/model source refused")
	}
	previous := choice
	previous.RouteGeneration--
	previousBinding := previous.BindingProjection()
	receipt.ActualBinding, receipt.ActualRouteModel = &previousBinding, &previous
	if !nativeCatalogSourceMatches(receipt, snapshot) {
		t.Fatal("a historical route generation blocked the same account, payer, model and native home")
	}
	previous.BillingLaneID = "other-payer"
	if nativeCatalogSourceMatches(receipt, snapshot) {
		t.Fatal("different payer was used as refresh source")
	}
	other := choice
	other.VendorModelID = "other-model"
	otherBinding := other.BindingProjection()
	receipt.ActualBinding, receipt.ActualRouteModel = &otherBinding, &other
	if nativeCatalogSourceMatches(receipt, snapshot) {
		t.Fatal("different model was used as refresh source")
	}
	receipt.ActualBinding, receipt.ActualRouteModel = &binding, nil
	if nativeCatalogSourceMatches(receipt, snapshot) {
		t.Fatal("legacy binding receipt was used as unbound refresh source")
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
