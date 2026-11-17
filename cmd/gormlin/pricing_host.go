package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/pricing"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// A source with a successful snapshot is fetched again when that snapshot is
// pricingMaxAge old; a source whose fetch failed is fetched again
// pricingCheckInterval after that attempt, so a price list that did not load
// at startup is not missing for a day. One timer is armed for the earliest of
// those moments (nextRefresh); nothing wakes in between.
const pricingCheckInterval = 5 * time.Minute
const pricingMaxAge = 24 * time.Hour

// pricingInventoryGap is the least time between two looks that model
// inventory changes started. Both start at boot and model discovery keeps
// nothing across a restart (internal/modeldiscovery memory.go), so a pricing
// page fetched before the account's model list was read maps no Anthropic
// row to a model and every Anthropic price is missing until it is re-mapped;
// each change to the inventory is the moment to look. The look is in memory;
// it refetches only when a row is recoverable, and once per source and
// inventory fingerprint (refreshForIdentityGap).
var pricingInventoryGap = 5 * time.Second

// pricingInventoryChanges is the model inventory's change notification
// (modeldiscovery.Authority.SubscribeInventory).
type pricingInventoryChanges interface {
	SubscribeInventory() *statewatch.Signal
}

type pricingHost struct {
	*pricing.Store
	cancel           context.CancelFunc
	done             chan struct{}
	log              *slog.Logger
	identityMu       sync.Mutex
	identityAttempts map[string]string
	// settleAttempts: when each source, or each OpenAI-compatible account's
	// price list, was last fetched for a request that needed its price
	// (settledQuote). Guarded by identityMu.
	settleAttempts map[string]time.Time
	// compatPriceList reads one OpenAI-compatible account's price list
	// (providerhost.Resources.ReadCompatPriceList); nil without providers.
	compatPriceList func(context.Context, string) string
}

func newPricingHost(lifetime context.Context, inventory seam.PricingModelInventory, log *slog.Logger) *pricingHost {
	return newPricingHostWithStore(lifetime, pricing.NewStore(log, nil, inventory), inventory, log)
}

func newPricingHostWithStore(lifetime context.Context, store *pricing.Store, inventory seam.PricingModelInventory, log *slog.Logger) *pricingHost {
	ctx, cancel := context.WithCancel(lifetime)
	host := &pricingHost{Store: store, cancel: cancel, done: make(chan struct{}), log: log,
		identityAttempts: make(map[string]string), settleAttempts: make(map[string]time.Time)}
	var changes *statewatch.Signal
	if source, ok := inventory.(pricingInventoryChanges); ok {
		changes = source.SubscribeInventory()
	}
	go host.run(ctx, changes)
	return host
}

func (h *pricingHost) Status(ctx context.Context) (seam.PricingStatusReply, error) {
	out, err := h.Store.Status(ctx)
	out.RefreshPolicy = &seam.PricingRefreshPolicy{Enabled: true,
		CheckIntervalSeconds: int64(pricingCheckInterval.Seconds()), MaxAgeSeconds: int64(pricingMaxAge.Seconds())}
	return out, err
}

func (h *pricingHost) Close() {
	if h == nil {
		return
	}
	h.cancel()
	<-h.done
}

// run looks at the sources once at start, then at the earliest moment one is
// due a refresh, and when the model inventory changes (a snapshot may now map
// to models it could not name).
func (h *pricingHost) run(ctx context.Context, inventory *statewatch.Signal) {
	defer close(h.done)
	defer inventory.Close()
	h.log.Info("pricing refresh started", "module", "pricing", "receipt", true,
		"wakes_on", "each source's next refresh time (its snapshot 24h old, or 5m after a failed fetch); a model inventory change")
	statewatch.Loop{Wake: inventory.C(), Gap: pricingInventoryGap, Pass: func(time.Time) time.Time {
		h.refreshDue(ctx)
		return h.nextRefresh(ctx)
	}}.Run(ctx)
}

// nextRefresh is the earliest moment a source is due: its snapshot reaching
// pricingMaxAge, or pricingCheckInterval after a fetch that did not succeed.
func (h *pricingHost) nextRefresh(ctx context.Context) time.Time {
	now := time.Now().UTC()
	status, err := h.Store.Status(ctx)
	if err != nil {
		return now.Add(pricingCheckInterval)
	}
	var next time.Time
	for _, source := range status.Sources {
		at := now.Add(pricingCheckInterval)
		switch {
		case source.State == "available" && source.ParserVersion == pricing.ParserVersion && source.LastSuccessAt != nil:
			at = source.LastSuccessAt.Add(pricingMaxAge)
		case source.LastObservedAt != nil:
			at = source.LastObservedAt.Add(pricingCheckInterval)
		}
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	h.log.Debug("pricing refresh armed", "module", "pricing", "next_refresh_at", next, "sources", len(status.Sources))
	return next
}

func (h *pricingHost) refreshDue(ctx context.Context) {
	status, err := h.Store.Status(ctx)
	if err != nil {
		if ctx.Err() == nil {
			h.log.Warn("pricing refresh status unavailable", "effect", "prices_not_refreshed_this_cycle", "module", "pricing", "cause", err)
		}
		return
	}
	now := time.Now().UTC()
	for _, source := range status.Sources {
		if ctx.Err() != nil {
			return
		}
		// A snapshot an older parser produced is refreshed now: its rates can
		// lack price bands this build reads (OpenAI's long-context tier).
		current := source.ParserVersion == pricing.ParserVersion
		if source.State == "available" && current && source.LastSuccessAt != nil && now.Sub(*source.LastSuccessAt) < pricingMaxAge {
			h.refreshForIdentityGap(ctx, source)
			continue
		}
		if source.State != "available" && source.LastObservedAt != nil && now.Sub(*source.LastObservedAt) < pricingCheckInterval {
			continue
		}
		refreshCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, err := h.Refresh(refreshCtx, source.VendorID)
		cancel()
		if err != nil && ctx.Err() == nil {
			h.log.Warn("pricing refresh did not settle", "effect", "prices_not_refreshed_this_cycle", "module", "pricing", "vendor_id", source.VendorID, "cause", err)
		}
	}
}

var _ seam.PricingAuthority = (*pricingHost)(nil)

// attachCompatRates sends the stated rates of OpenAI-compatible accounts to
// pricing: those their settings state, published as their routes were
// prepared before pricing opened, and those their model listings state. It
// also lets a request that needs an account's price have its price list read.
func attachCompatRates(providers *providerhost.Resources, prices *pricingHost) {
	if providers != nil && prices != nil {
		providers.CompatRates.Set(prices.Store)
		prices.compatPriceList = providers.ReadCompatPriceList
	}
}
