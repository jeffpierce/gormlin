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

const pricingCheckInterval = time.Hour
const pricingMaxAge = 24 * time.Hour

type pricingHost struct {
	*pricing.Store
	cancel           context.CancelFunc
	done             chan struct{}
	log              *slog.Logger
	identityMu       sync.Mutex
	identityAttempts map[string]string
}

func newPricingHost(lifetime context.Context, inventory seam.PricingModelInventory, log *slog.Logger) *pricingHost {
	return newPricingHostWithStore(lifetime, pricing.NewStore(log, nil, inventory), log)
}

func newPricingHostWithStore(lifetime context.Context, store *pricing.Store, log *slog.Logger) *pricingHost {
	ctx, cancel := context.WithCancel(lifetime)
	host := &pricingHost{Store: store, cancel: cancel, done: make(chan struct{}), log: log,
		identityAttempts: make(map[string]string)}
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
	for {
		h.refreshDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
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

var _ seam.PricingAuthority = (*pricingHost)(nil)

// attachCompatRates sends the stated rates of OpenAI-compatible accounts from
// their model listings to pricing; the providers open before pricing does.
func attachCompatRates(providers *providerhost.Resources, prices *pricingHost) {
	if providers != nil && prices != nil {
		providers.CompatRates.Set(prices.Store)
	}
}
