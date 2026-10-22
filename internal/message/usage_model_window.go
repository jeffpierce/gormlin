package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainModelWindow attaches route-inventory window evidence to the admission
// and records which window the shared resolution order chose for it. Only an
// inventory limit is retained as evidence; vendor-documented, configured and
// default windows are resolved again at every measurement.
func (a *Authority) retainModelWindow(ctx context.Context, attribution *seam.UsageAttribution) {
	if attribution.SelectedRouteModel == nil || a.readModelWindow == nil {
		return
	}
	choice := attribution.SelectedRouteModel
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	window, reason := a.readModelWindow(readCtx, *choice)
	cancel()
	var inventoryLimit int64
	if reason == "" && window != nil && window.InputTokenLimit > 0 {
		inventoryLimit = window.InputTokenLimit
		attribution.ModelWindow = window
	} else if reason == "" {
		reason = "model_input_limit_unavailable"
	}
	resolved := contextbudget.ResolveWindow(contextbudget.WindowInput{RouteTypeID: string(choice.RouteTypeID),
		VendorModelID: choice.VendorModelID, Provider: inventoryLimit,
		ProviderSource: seam.ContextWindowSourceRouteInventory, MissingReason: reason,
		Configured: attribution.ContextWindowTokens, FullInputWindow: attribution.FullInputWindow})
	if attribution.ModelWindow != nil {
		a.log.Info("message: request model window attached to admission", "module", "message",
			"attempt_id", attribution.AttemptID, "observation_id", window.ObservationID,
			"model_id", window.VendorModelID, "input_token_limit", window.InputTokenLimit,
			"window_source", resolved.Source, "window_tokens", resolved.Tokens,
			"window_capped", resolved.Capped, "window_model_limit_tokens", resolved.ModelLimit,
			"window_price_tier_tokens", resolved.PriceTier, "window_long_context_opt_in", resolved.OptIn)
		return
	}
	a.log.Info("message: request model window resolved without inventory limit", "module", "message",
		"attempt_id", attribution.AttemptID, "observation_id", choice.ObservationID,
		"route_type_id", choice.RouteTypeID, "model_id", choice.VendorModelID,
		"inventory_reason", reason, "window_source", resolved.Source,
		"window_tokens", resolved.Tokens, "window_vendor", resolved.Vendor, "window_doc_url", resolved.DocURL,
		"window_derived", resolved.Derived, "window_capped", resolved.Capped,
		"window_model_limit_tokens", resolved.ModelLimit, "window_price_tier_tokens", resolved.PriceTier,
		"window_price_tier_doc_url", resolved.PriceTierDocURL, "window_long_context_opt_in", resolved.OptIn)
}
