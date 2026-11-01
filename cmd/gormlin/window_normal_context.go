package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/contextwindow"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// Chat and the prime keyframe read the same durable request/inventory join.
// Neither source can infer a limit from the model name or day totals.
func makeContextWindowReader(store *usage.Store, inventory *modeldiscovery.Authority) func(context.Context,
	seam.OpaqueID, seam.BindingCoordinate, *seam.RouteModelCoordinate) seam.ContextWindowMeasurement {
	return func(ctx context.Context, conversationID seam.OpaqueID, binding seam.BindingCoordinate,
		routeModel *seam.RouteModelCoordinate) seam.ContextWindowMeasurement {
		if store == nil || inventory == nil {
			return contextwindow.Unavailable(conversationID, "context_authority_unavailable")
		}
		target := contextwindow.Target{ConversationID: conversationID, Binding: &binding}
		if routeModel != nil {
			choice := routeModel.RouteModelIntent
			target.RouteModel = &choice
		}
		return contextwindow.Measure(ctx, store, inventory, target)
	}
}

func makeModelWindowReader(inventory *modeldiscovery.Authority) func(context.Context,
	seam.RouteModelCoordinate) (*seam.UsageModelWindow, string) {
	return func(ctx context.Context, choice seam.RouteModelCoordinate) (*seam.UsageModelWindow, string) {
		if inventory == nil {
			return nil, "model_inventory_unavailable"
		}
		return contextwindow.ObserveModelWindow(ctx, inventory, choice)
	}
}
