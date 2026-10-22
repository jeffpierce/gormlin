package contextwindow

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWindowCaptureUsesActualRefreshedInventoryReceipt(t *testing.T) {
	stamp := time.Now().UTC()
	limit := int64(1000000)
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "anthropic", RouteGeneration: 18,
		CredentialReference: "credential", CredentialGeneration: 18, ConfigurationRevision: 39,
		BillingLaneID: "payer", VendorModelID: "claude-haiku-5-5", ExecutionMode: seam.ExecutionModeOrdinary,
		ObservationID: "accepted-picker-receipt"}, ObservationAt: stamp.Add(-time.Minute)}
	observation := &modeldiscovery.RouteObservation{ID: "actual-refreshed-receipt", FinishedAt: &stamp, Outcome: modeldiscovery.Success,
		CredentialGeneration: 18, Models: []seam.ProviderModel{{ID: choice.VendorModelID, InputTokenLimit: &limit}}}
	inventory := inventoryReader{snapshot: modeldiscovery.RouteSnapshot{Current: true,
		LatestAttempt: observation, LastSuccess: observation}}
	window, reason := ObserveModelWindow(context.Background(), inventory, choice)
	if reason != "" || window == nil || window.ObservationID != observation.ID ||
		window.ObservedAt == nil || !window.ObservedAt.Equal(stamp) || window.InputTokenLimit != limit ||
		choice.ObservationID != "accepted-picker-receipt" {
		t.Fatalf("picker refresh discarded or rewrote model-window evidence: %+v %q", window, reason)
	}
	a := seam.UsageAttribution{AttemptID: "attempt", SelectedRouteModel: &choice, ModelWindow: window}
	if evidence := retainedWindow(a); evidence == nil || !evidence.observed.Equal(stamp) {
		t.Fatalf("independent current receipt could not survive persistence: %+v", evidence)
	}
	window.ObservedAt = nil
	if retainedWindow(a) != nil {
		t.Fatal("different old receipt borrowed the accepted coordinate's timestamp")
	}
	window.ObservationID = choice.ObservationID
	if evidence := retainedWindow(a); evidence == nil || !evidence.observed.Equal(choice.ObservationAt) {
		t.Fatalf("exact legacy coordinate did not retain its real time: %+v", evidence)
	}
	// The penultimate witnessed admission landed inside a timer refresh. Its
	// retained successful capability remains qualified even if the refresh fails.
	inventory.snapshot.Stale = true
	inventory.snapshot.LatestAttempt = &modeldiscovery.RouteObservation{ID: "new-refresh"}
	if window, reason := ObserveModelWindow(context.Background(), inventory, choice); window == nil || reason != "" || window.ObservationID != observation.ID {
		t.Fatalf("in-flight refresh discarded successful capability: %+v %q", window, reason)
	}
	inventory.snapshot.LatestAttempt.Outcome = modeldiscovery.Failed
	if window, reason := ObserveModelWindow(context.Background(), inventory, choice); window == nil || reason != "" {
		t.Fatalf("failed refresh revoked successful capability: %+v %q", window, reason)
	}
	inventory.snapshot.Current = false
	if window, reason := ObserveModelWindow(context.Background(), inventory, choice); window != nil || reason != "route_inventory_stale" {
		t.Fatalf("unqualified route produced a new capture: %+v %q", window, reason)
	}
}
