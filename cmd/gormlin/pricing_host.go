package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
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

// newPricingHost opens pricing on the real store, parser and valuator, but
// reads prices only from the fixed local page below: the transport refuses
// every other source, so the pilot makes no request. Ollama's page is read
// once, here, before the host is handed out; the timer is not armed because
// the page is constant and re-reading it would only repeat that read.
func newPricingHost(lifetime context.Context, inventory seam.PricingModelInventory, log *slog.Logger) *pricingHost {
	client := &http.Client{Timeout: 20 * time.Second, Transport: ramPriceTransport{}}
	store := pricing.NewStore(log, client, inventory)
	reply, err := store.Refresh(lifetime, "ollama")
	if err != nil || reply.Snapshot == nil {
		cause := reply.Status.FailureCause
		switch {
		case err != nil:
			cause = err.Error()
		case cause == "":
			cause = "snapshot_missing"
		}
		log.Error("pricing startup refresh failed", "receipt", true, "module", "pricing", "vendor_id", "ollama",
			"decision", "run_without_prices", "cause", cause,
			"effect", "every Ollama attempt in this run would be valued as unpriced")
		panic("pricing: ollama startup refresh failed: " + cause)
	}
	log.Info("pricing reads served from a fixed local page", "receipt", true, "module", "pricing",
		"vendor_id", "ollama", "snapshot_id", string(reply.Snapshot.SnapshotID), "rate_count", len(reply.Snapshot.Rates),
		"decision", "offline_source_only", "cause", "the pilot measures pricing without a network; other sources refuse")
	done := make(chan struct{})
	close(done)
	return &pricingHost{Store: store, cancel: func() {}, done: done, log: log,
		identityAttempts: make(map[string]string), settleAttempts: make(map[string]time.Time)}
}

// ramOllamaPricingPage is what https://ollama.com/pricing returns to this build:
// one synthetic model, beam, in the shape the real Ollama parser reads (unit
// sentence, four header cells, a /library/ link per row) and no off-peak row.
const ramOllamaPricingPage = `<section><p>Pay as you go with usage credits. Prices are per million tokens.</p>
<div><table><thead><tr><th>Model</th><th>Input</th><th>Cached input</th><th>Output</th></tr></thead>
<tbody><tr><td><a href="/library/beam">beam</a></td><td>$0.125</td><td>$0.015</td><td>$0.40</td></tr></tbody>
</table></div></section>`

// ramPriceTransport serves that one page from memory. Any other URL is an
// explicit offline failure: no request leaves this process.
type ramPriceTransport struct{}

func (ramPriceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || req.URL.Scheme != "https" || req.URL.Host != "ollama.com" || req.URL.Path != "/pricing" {
		return nil, fmt.Errorf("offline_pricing_source_refused: %s", req.URL)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/html"}},
		Body: io.NopCloser(strings.NewReader(ramOllamaPricingPage)), Request: req}, nil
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
