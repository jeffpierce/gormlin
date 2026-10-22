package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Preparation and keyframes consume the same bounded, host-qualified read.
// Unknown evidence is an observation, never permission to invent a model limit.
func (a *Authority) contextMeasurement(ctx context.Context, conversationID seam.OpaqueID,
	binding seam.BindingCoordinate, routeModel *seam.RouteModelCoordinate) seam.ContextWindowMeasurement {
	unknown := func(reason string) seam.ContextWindowMeasurement {
		return seam.ContextWindowMeasurement{Status: "unknown", Reason: reason, ConversationID: conversationID}
	}
	if a.readContextWindow == nil {
		return unknown("context_reader_unavailable")
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	measurement := a.readContextWindow(readCtx, conversationID, binding, routeModel)
	if measurement.ConversationID != conversationID {
		return unknown("conversation_mismatch")
	}
	if (measurement.Status == "observed" || measurement.Status == "estimated") && (measurement.ModelID != binding.VendorModelID ||
		(routeModel == nil && measurement.SelectedBindingID != binding.ModelBindingID)) {
		return unknown("selected_target_mismatch")
	}
	return measurement
}
