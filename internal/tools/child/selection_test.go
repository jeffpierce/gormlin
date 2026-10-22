package child

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func testRouteModel(model string) seam.RouteModelCoordinate {
	return seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-OPENAI-API-HTTP",
		RouteGeneration: 3, CredentialReference: "credential", CredentialGeneration: 4,
		ConfigurationRevision: 7, BillingLaneID: "payer", VendorModelID: model,
		ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "observation",
	}, ObservationAt: time.Date(2026, time.September, 24, 1, 0, 0, 0, time.UTC)}
}

func TestRouteModelParentChildUsesCapturedSelectionWithoutBinding(t *testing.T) {
	parent := testRouteModel("gpt-parent")
	accepted := seam.Accepted{Envelope: seam.Envelope{ConfigRevision: seam.ConfigRevisionInt(7)},
		SelectedBinding: parent.BindingProjection(), SelectedRouteModel: &parent}
	cfg := Config{QualifyRouteModel: func(_ context.Context, _ seam.ConfigRevision, intent seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		if !seam.SameRouteModelSelection(intent, parent.RouteModelIntent) {
			t.Fatal("inherited child changed the captured parent's selected target")
		}
		return parent, seam.UsageBindingMetadata{}, nil
	}}
	selected, err := childSelection(context.Background(), cfg, config.Snapshot{Revision: 7}, params{}, accepted)
	if err != nil {
		t.Fatal(err)
	}
	if selected.binding != (seam.WorkBindingIntent{}) || selected.parentBinding != nil ||
		selected.routeModel == nil || *selected.routeModel != parent ||
		selected.parentRouteModel == nil || *selected.parentRouteModel != parent {
		t.Fatalf("route/model parent changed or created a binding: %#v", selected)
	}
	if _, err := childSelection(context.Background(), Config{}, config.Snapshot{Revision: 7},
		params{BindingID: "legacy-binding"}, accepted); err == nil {
		t.Fatal("a route/model parent admitted a new binding-based child")
	}
}

func TestExplicitChildRouteModelIsQualifiedAtParentRevision(t *testing.T) {
	parent := testRouteModel("gpt-parent")
	child := testRouteModel("gpt-child")
	accepted := seam.Accepted{Envelope: seam.Envelope{ConfigRevision: seam.ConfigRevisionInt(7)},
		SelectedBinding: parent.BindingProjection(), SelectedRouteModel: &parent}
	qualifications := 0
	cfg := Config{QualifyRouteModel: func(_ context.Context, revision seam.ConfigRevision, intent seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		qualifications++
		if revision.String() != "7" || intent != child.RouteModelIntent {
			t.Fatal("child qualifier received a different target")
		}
		return child, seam.UsageBindingMetadata{}, nil
	}}
	selected, err := childSelection(context.Background(), cfg, config.Snapshot{Revision: 7},
		params{RouteModel: &child.RouteModelIntent}, accepted)
	if err != nil || qualifications != 1 || selected.routeModel == nil || *selected.routeModel != child ||
		selected.parentRouteModel == nil || *selected.parentRouteModel != parent || selected.binding != (seam.WorkBindingIntent{}) {
		t.Fatalf("explicit child route was not qualified and captured: selection=%#v qualifications=%d err=%v", selected, qualifications, err)
	}
}
