package usage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPreviousCompletedContextAttemptSurvivesCredentialRefreshOnly(t *testing.T) {
	ctx := context.Background()
	db, err := homes.Open(filepath.Dir(filepath.Join(t.TempDir(), "usage.db")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db, nil)
	base := time.Now().UTC().Add(-time.Minute)
	ordinary := seam.BindingCoordinate{AccountID: "account-a", RouteInstanceID: "route-a", RouteTypeID: "openai",
		ModelBindingID: "binding-a", VendorModelID: "model-a", ExecutionMode: seam.ExecutionModeOrdinary}
	otherAccount := ordinary
	otherAccount.AccountID = "account-b"
	otherModel := ordinary
	otherModel.VendorModelID = "model-b"
	add := func(id, credential string, binding seam.BindingCoordinate, purpose string, admitted time.Time) {
		t.Helper()
		attribution := seam.UsageAttribution{AttemptID: seam.OpaqueID(id), OperationID: seam.OpaqueID(id + "-op"),
			ConversationID: "conversation", Purpose: purpose, SelectedBinding: binding,
			CredentialReferenceID: seam.CredentialReferenceID(credential), CredentialGeneration: int64(len(credential)),
			Metadata:   seam.UsageBindingMetadata{VendorID: "openai", BillingLaneID: "subscription", IntendedClass: "subscription"},
			AdmittedAt: admitted}
		attribution.SelectedRouteModel = &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
			AccountID: binding.AccountID, RouteInstanceID: binding.RouteInstanceID, RouteTypeID: binding.RouteTypeID,
			RouteGeneration: 1, CredentialReference: seam.CredentialReferenceID(credential),
			CredentialGeneration: int64(len(credential)), ConfigurationRevision: 1,
			BillingLaneID: seam.OpaqueID("subscription"), VendorModelID: binding.VendorModelID,
			ExecutionMode: binding.ExecutionMode}, ObservationProvenance: seam.RouteModelObservationUnavailable}
		if err := store.BeginAttempt(ctx, attribution); err != nil {
			t.Fatal(err)
		}
		if err := store.MarkEffect(ctx, attribution.AttemptID, seam.UsageEffect{ObservedAt: admitted.Add(500 * time.Millisecond)}); err != nil {
			t.Fatal(err)
		}
		input := int64(120)
		if err := store.Observe(ctx, attribution.AttemptID, seam.UsageObservation{Source: "test", Scope: "request_cumulative",
			Counters: seam.UsageCounters{InputTokens: &input}, ObservedAt: admitted.Add(time.Second), Complete: true}); err != nil {
			t.Fatal(err)
		}
		if err := store.FinishAttempt(ctx, attribution.AttemptID, seam.UsageAttemptResult{Outcome: "completed", FinishedAt: admitted.Add(2 * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	add("prior", "credential-old", ordinary, "", base)
	add("compaction", "credential-old", ordinary, "context_compaction", base.Add(time.Second))
	add("other-account", "credential-new", otherAccount, "", base.Add(2*time.Second))
	add("other-model", "credential-new", otherModel, "", base.Add(3*time.Second))

	latest := seam.UsageAttribution{AttemptID: "current", ConversationID: "conversation", SelectedBinding: ordinary,
		CredentialReferenceID: "credential-new", CredentialGeneration: 99,
		Metadata: seam.UsageBindingMetadata{VendorID: "openai", BillingLaneID: "subscription"}, AdmittedAt: base.Add(4 * time.Second)}
	latest.SelectedRouteModel = &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: ordinary.AccountID, RouteInstanceID: ordinary.RouteInstanceID, RouteTypeID: ordinary.RouteTypeID,
		RouteGeneration: 2, CredentialReference: "credential-new", CredentialGeneration: 99,
		ConfigurationRevision: 2, BillingLaneID: "subscription", VendorModelID: ordinary.VendorModelID,
		ExecutionMode: ordinary.ExecutionMode}, ObservationProvenance: seam.RouteModelObservationUnavailable}
	got, err := store.PreviousCompletedContextAttempt(ctx, latest)
	if err != nil || got == nil {
		t.Fatalf("previous context attempt: view=%+v err=%v", got, err)
	}
	if got.Attribution.AttemptID != "prior" || got.Attribution.CredentialReferenceID != "credential-old" {
		t.Fatalf("credential refresh or unrelated attempt changed historical selection: attempt=%q credential=%q",
			got.Attribution.AttemptID, got.Attribution.CredentialReferenceID)
	}
}
