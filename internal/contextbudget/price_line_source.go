package contextbudget

import (
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The price line comes from published pricing (seam.PriceLineSource), one
// source for every vendor. Host composition installs it once, the way the
// process-wide spawn observer is installed; until then, and for a vendor whose
// pricing has not been read yet, no model has a price line and nothing is
// capped. That state is logged when it begins and when it ends.

type priceLineHolder struct {
	source seam.PriceLineSource
	log    *slog.Logger
}

var priceLines atomic.Pointer[priceLineHolder]

// SetPriceLineSource installs the price-line source. nil removes it.
func SetPriceLineSource(source seam.PriceLineSource, log *slog.Logger) {
	if source == nil {
		priceLines.Store(nil)
		return
	}
	if log == nil {
		log = slog.Default()
	}
	priceLines.Store(&priceLineHolder{source: source, log: log})
}

// routePricingVendor names the pricing vendor whose published per-token rates
// bill requests on this route. Ollama Cloud bills per token, on both its
// direct and its local-relay route, whatever those route type names say.
// Subscription, CLI, local-model and compatible-endpoint routes are not billed
// per token from a published page, so they have none and stay uncapped. A
// vendor named here gets a price line only when its published rows carry one.
func routePricingVendor(routeTypeID string) string {
	switch routeTypeID {
	case providerconfig.RouteTypeOpenAIAPIHTTP:
		return seam.PricingSourceOpenAI
	case providerconfig.RouteTypeAnthropicAPIMessages:
		return seam.PricingSourceAnthropic
	case providerconfig.RouteTypeGeminiAPIGenerateContent:
		return seam.PricingSourceGemini
	case providerconfig.RouteTypeOllamaSubscriptionCloudHTTP, providerconfig.RouteTypeOllamaSubscriptionLocalRelay:
		return seam.PricingSourceOllama
	}
	return ""
}

var priceLineStates = struct {
	sync.Mutex
	last map[string]string
}{last: map[string]string{}}

// notePriceLineState logs a vendor's availability only when it changes.
func notePriceLineState(h *priceLineHolder, vendor, state string) {
	priceLineStates.Lock()
	changed := priceLineStates.last[vendor] != state
	priceLineStates.last[vendor] = state
	priceLineStates.Unlock()
	if !changed {
		return
	}
	if state == "no_snapshot" {
		h.log.Warn("context budget: no pricing snapshot yet, so no model has a price line and windows are not capped",
			"module", "contextbudget", "vendor_id", vendor, "effect", "window_not_capped_at_price_line")
		return
	}
	h.log.Info("context budget: pricing snapshot available, price lines apply", "module", "contextbudget", "vendor_id", vendor)
}

// lookupPriceLine is the price line for the exact model on this route, or
// zero when the route is not billed per token, no snapshot exists, or the
// model has none.
func lookupPriceLine(routeTypeID, modelID string) seam.PriceLine {
	vendor := routePricingVendor(routeTypeID)
	h := priceLines.Load()
	if vendor == "" || modelID == "" || h == nil {
		return seam.PriceLine{}
	}
	if !h.source.SnapshotAvailable(vendor) {
		notePriceLineState(h, vendor, "no_snapshot")
		return seam.PriceLine{}
	}
	notePriceLineState(h, vendor, "available")
	line, ok := h.source.PriceLine(vendor, modelID)
	if !ok || line.Tokens <= 0 {
		return seam.PriceLine{}
	}
	return line
}
