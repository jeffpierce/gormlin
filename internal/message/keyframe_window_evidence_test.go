package message

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestKeyframePreservesHostQualifiedIndependentWindowEvidence(t *testing.T) {
	used, window := int64(58565), int64(1000000)
	stamp := time.Now().UTC()
	choice := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		VendorModelID: "claude-haiku-5-5", ObservationID: "refreshed-picker"}}
	measurement := seam.ContextWindowMeasurement{Status: "observed", ConversationID: "conversation",
		Reason: "last_provider_request_retained_window", InputTokens: &used, WindowTokens: &window,
		ModelID: choice.VendorModelID, AttemptID: "latest-round", ObservationID: "retained-inventory",
		WindowAttemptID: "earlier-round", WindowObservedAt: &stamp}
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		readContextWindow: func(context.Context, seam.OpaqueID, seam.BindingCoordinate, *seam.RouteModelCoordinate) seam.ContextWindowMeasurement {
			return measurement
		}}
	render := func() string {
		return a.harnessKeyframe(context.Background(), stamp, seam.Transcript{}, "conversation",
			choice.BindingProjection(), choice, seam.ResolvedPermissionTier{}, "high", 65536, seam.ContextCompactionSettings{}, nil)
	}
	frame := render()
	if !strings.Contains(frame, "ctx 6% used of 852k usable") || strings.Contains(frame, "inventory") || strings.Contains(frame, "attempt") {
		t.Fatalf("host-qualified context was not compactly rendered: %s", frame)
	}
	measurement.Reason = "last_provider_request_inventory_window"
	if updated := render(); updated != frame {
		t.Fatalf("diagnostic provenance leaked into compact context stamp: %s", updated)
	}
	measurement.ModelID = "different-model"
	if frame := render(); !strings.Contains(frame, "ctx ?") {
		t.Fatalf("model identity guard was lost: %s", frame)
	}
	measurement.ModelID, measurement.ConversationID = choice.VendorModelID, "other-conversation"
	if frame := render(); !strings.Contains(frame, "ctx ?") {
		t.Fatalf("conversation identity guard was lost: %s", frame)
	}
}
