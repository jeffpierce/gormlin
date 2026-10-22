package jobs

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestForegroundAcceptsOnlyOneExactSelection(t *testing.T) {
	parent := seam.JobParent{Binding: seam.WorkBindingIntent{ModelBindingID: "binding"}, ConfigRevision: seam.ConfigRevisionInt(2)}
	if !validForegroundSelection(parent) {
		t.Fatal("legacy binding parent refused")
	}
	parent.Binding = seam.WorkBindingIntent{}
	parent.RouteModel = &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", RouteGeneration: 1,
		CredentialReference: "credential", CredentialGeneration: 1, ConfigurationRevision: 2,
		BillingLaneID: "payer", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary,
		ObservationID: "observation",
	}, ObservationAt: time.Now().UTC()}
	if !validForegroundSelection(parent) {
		t.Fatal("unbound route-model parent refused")
	}
	parent.Binding.ModelBindingID = "binding"
	if validForegroundSelection(parent) {
		t.Fatal("mixed binding and route-model parent accepted")
	}
}
