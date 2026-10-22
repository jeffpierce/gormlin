package contextwindow

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type recentReader struct {
	attemptReader
	recent []seam.UsageAttemptView
}

func (r recentReader) RecentConversationAttempts(context.Context, seam.OpaqueID, int) ([]seam.UsageAttemptView, error) {
	return r.recent, nil
}

func TestMeasureEstimatesAcrossModelSwitch(t *testing.T) {
	intent := func(model string) seam.RouteModelIntent {
		return seam.RouteModelIntent{AccountID: "a", RouteInstanceID: "r", RouteTypeID: "ollama", RouteGeneration: 1,
			CredentialReference: "c", CredentialGeneration: 1, ConfigurationRevision: 5, BillingLaneID: "l",
			VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "inv"}
	}
	stamp := time.Now().UTC()
	used, window := int64(4099), int64(131072)
	attempt := func(id, model string, input *int64) seam.UsageAttemptView {
		return seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: seam.OpaqueID(id), ConversationID: "conv",
			SelectedRouteModel: &seam.RouteModelCoordinate{RouteModelIntent: intent(model)}},
			FinishedAt: &stamp, LastObservation: &seam.UsageObservation{Scope: "request_cumulative", Complete: input != nil,
				Counters: seam.UsageCounters{InputTokens: input}, ObservedAt: stamp}}
	}
	obs := &modeldiscovery.RouteObservation{ID: "inv", CredentialGeneration: 1, FinishedAt: &stamp, Outcome: modeldiscovery.Success,
		Models: []seam.ProviderModel{{ID: "gemma4", InputTokenLimit: &window}}}
	inv := inventoryReader{snapshot: modeldiscovery.RouteSnapshot{Current: true, LatestAttempt: obs, LastSuccess: obs}}
	target := intent("gemma4")
	tgt := Target{ConversationID: "conv", RouteModel: &target}

	// Latest attempt is another model with no usage; the older gemma4 count is used.
	views := []seam.UsageAttemptView{attempt("haiku", "haiku", nil), attempt("g4", "gemma4", &used)}
	m := Measure(context.Background(), recentReader{attemptReader{views[0]}, views}, inv, tgt)
	if m.Status != "estimated" || m.Reason != "previous_request_estimate" || *m.InputTokens != used || *m.WindowTokens != window || m.UsableTokens == nil {
		t.Fatalf("unexpected estimate: %+v", m)
	}
	// Latest attempt has usage but a different model: cross_model_estimate.
	views = []seam.UsageAttemptView{attempt("g3", "gemma3", &used)}
	m = Measure(context.Background(), recentReader{attemptReader{views[0]}, views}, inv, tgt)
	if m.Status != "estimated" || m.Reason != "cross_model_estimate" || m.MeasurementSource != seam.ContextMeasurementConversationEstimate {
		t.Fatalf("unexpected cross-model estimate: %+v", m)
	}
	// A target window the inventory cannot qualify still estimates, against
	// Gormlin's default window, and names why.
	m = Measure(context.Background(), recentReader{attemptReader{views[0]}, views}, inventoryReader{}, tgt)
	if m.Status != "estimated" || m.Reason != "cross_model_estimate" || m.WindowTokens == nil ||
		*m.WindowTokens != 200_000 || m.WindowSource != seam.ContextWindowSourceGormlinDefault || m.WindowSourceReason == "" {
		t.Fatalf("expected default-window estimate, got %+v", m)
	}
}
