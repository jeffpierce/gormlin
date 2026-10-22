package contextwindow

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMeasureRetainsHistoricalWindowAcrossPolicyAndRouteRevisionProvenance(t *testing.T) {
	const conversation = seam.OpaqueID("d0810e9a9254aa419b91158d16251036")
	const attempt = seam.OpaqueID("532128a8e0d8aff082a6fc5aade57f11")
	const acceptedObservation = seam.OpaqueID("0dfc6b29aa59fc0d701393f6046e6975")
	const currentChoiceObservation = seam.OpaqueID("041d7f7aa15c27e13bf9c357ada29364")
	windowAt := time.Date(2026, 10, 19, 4, 48, 32, 670709500, time.UTC)
	requestAt := time.Date(2026, 10, 19, 4, 49, 34, 185183600, time.UTC)
	finished := requestAt.Add(time.Second)
	used, limit := int64(15468), int64(262144)

	accepted := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: "cbab8ca6-3d05-498e-b173-4e73312b3680", RouteInstanceID: "b4b42881-331c-4500-8eb0-a01d43a96c36",
		RouteTypeID: "ollama", RouteGeneration: 17, CredentialReference: "credential",
		CredentialGeneration: 54, ConfigurationRevision: 131, BillingLaneID: "6a7a8999-43df-4be5-aa69-c54236eb7a61",
		VendorModelID: "qwen3:4b", ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: acceptedObservation,
	}, ObservationAt: windowAt}
	view := seam.UsageAttemptView{
		Attribution: seam.UsageAttribution{
			AttemptID: attempt, ConversationID: conversation, SelectedRouteModel: &accepted,
			SelectedBinding: accepted.BindingProjection(), CredentialReferenceID: accepted.CredentialReference,
			CredentialGeneration: accepted.CredentialGeneration, ConfigRevision: seam.ConfigRevisionInt(129),
			ModelWindow: &seam.UsageModelWindow{ObservationID: acceptedObservation, VendorModelID: "qwen3:4b",
				InputTokenLimit: limit, ObservedAt: &windowAt},
		},
		FinishedAt: &finished,
		LastObservation: &seam.UsageObservation{Scope: "request_cumulative", Complete: true,
			Counters: seam.UsageCounters{InputTokens: &used}, ObservedAt: requestAt},
	}
	// The saved choice was refreshed independently from the accepted usage
	// attribution. Revisions and observation IDs differ; semantic selection is exact.
	current := accepted.RouteModelIntent
	current.ConfigurationRevision = 129
	current.ObservationID = currentChoiceObservation
	got := Measure(context.Background(), attemptReader{view}, nil, Target{ConversationID: conversation, RouteModel: &current})
	if got.Status != "observed" || got.Reason != "last_provider_request_historical" ||
		got.ConversationID != conversation || got.AttemptID != attempt || got.ModelID != "qwen3:4b" ||
		got.InputTokens == nil || *got.InputTokens != used || got.WindowTokens == nil || *got.WindowTokens != limit ||
		got.ObservationID != acceptedObservation || got.RequestObservationID != acceptedObservation ||
		got.WindowAttemptID != attempt || got.WindowObservedAt == nil || !got.WindowObservedAt.Equal(windowAt) ||
		got.SelectedBindingID != "" {
		t.Fatalf("retained provider context lost its exact historical provenance: %+v", got)
	}
}
