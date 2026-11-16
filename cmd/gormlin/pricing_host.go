package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/pricing"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// pricingCheckInterval is how often the sources are looked at. A source with
// a successful snapshot is fetched again only when that snapshot is older than
// pricingMaxAge; a source that failed is fetched again at the next look, so a
// price list that did not load at startup is not missing for an hour.
const pricingCheckInterval = 5 * time.Minute
const pricingMaxAge = 24 * time.Hour

// pricingIdentityCheckInterval is how often a saved snapshot is checked
// against the model inventory. Both start at boot and model discovery keeps
// nothing across a restart (internal/modeldiscovery memory.go), so a pricing
// page fetched before the account's model list was read maps no Anthropic
// row to a model and every Anthropic price is missing until it is re-mapped.
// The check is in memory; it refetches only when a row is recoverable, and
// once per source and inventory fingerprint (refreshForIdentityGap).
var pricingIdentityCheckInterval = 30 * time.Second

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
	return newPricingHostWithStore(lifetime, pricing.NewStore(log, nil, inventory), log)
}

func newPricingHostWithStore(lifetime context.Context, store *pricing.Store, log *slog.Logger) *pricingHost {
	ctx, cancel := context.WithCancel(lifetime)
	host := &pricingHost{Store: store, cancel: cancel, done: make(chan struct{}), log: log,
		identityAttempts: make(map[string]string), settleAttempts: make(map[string]time.Time)}
	go host.run(ctx)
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

func (h *pricingHost) run(ctx context.Context) {
	defer close(h.done)
	ticker := time.NewTicker(pricingCheckInterval)
	defer ticker.Stop()
	identity := time.NewTicker(pricingIdentityCheckInterval)
	defer identity.Stop()
	h.refreshDue(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.refreshDue(ctx)
		case <-identity.C:
			h.identityGaps(ctx)
		}
	}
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

// identityGaps re-maps each saved snapshot whose rows the current model
// inventory can now name (refreshForIdentityGap).
func (h *pricingHost) identityGaps(ctx context.Context) {
	status, err := h.Store.Status(ctx)
	if err != nil {
		return
	}
	for _, source := range status.Sources {
		if ctx.Err() != nil {
			return
		}
		if source.State == "available" && source.SnapshotID != "" {
			h.refreshForIdentityGap(ctx, source)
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
