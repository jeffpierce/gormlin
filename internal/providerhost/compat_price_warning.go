package providerhost

import (
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

// compatPriceWarned holds the routes this process has already warned about,
// so each account saved before the price rule is named once, when its route
// is first prepared (at start for an account that already exists).
var compatPriceWarned sync.Map

// warnCompatPriceMissing names an OpenAI-compatible account that breaks the
// price rule (providerconfig.CompatNeedsPrice): a host that is not on this
// computer saved without a price. Such configuration still loads and sends;
// this says what it costs and how to fix it. It names no URL.
func warnCompatPriceMissing(log *slog.Logger, accountID, routeID string, settings providerconfig.CompatSettings) {
	if log == nil || !providerconfig.CompatNeedsPrice(settings) {
		return
	}
	if _, seen := compatPriceWarned.LoadOrStore(routeID, struct{}{}); seen {
		return
	}
	log.Warn("openai-compat account has no price", "module", "providerhost",
		"effect", "its spending is not measured and a money ceiling holds its requests; set a price for it in Admin, 0 if the host is free",
		"account_id", accountID, "route_instance_id", routeID, "host_class", providerconfig.CompatHostClass(settings.BaseURL),
		"host_kind", settings.HostKind, "price_source", settings.PriceSource)
}
