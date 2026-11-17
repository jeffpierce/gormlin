package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/pricing"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// lateInventory is a model list that is empty until the account's discovery
// succeeds, as at boot (internal/modeldiscovery keeps nothing across a restart).
// Like the real inventory it reports each successful listing.
type lateInventory struct {
	mu         sync.Mutex
	identities []seam.PricingModelIdentity
	changes    statewatch.Hub
}

func (l *lateInventory) ExactPricingIdentities(context.Context, string) ([]seam.PricingModelIdentity, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]seam.PricingModelIdentity(nil), l.identities...), nil
}

func (l *lateInventory) SubscribeInventory() *statewatch.Signal { return l.changes.Subscribe() }

// anthropicPage serves a synthetic published Anthropic pricing table for the
// Anthropic source and refuses every other source.
type anthropicPage struct{ fetches int }

func (p *anthropicPage) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "platform.claude.com" {
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: r}, nil
	}
	p.fetches++
	page := `<html><body><h2>Model pricing</h2><table>
<tr><th>Model</th><th>Input</th><th>5m write</th><th>1h write</th><th>Cache hit</th><th>Output</th></tr>
<tr><td>Claude Haiku 5.5</td><td>$0.10 / MTok</td><td>$0.125 / MTok</td><td>$0.20 / MTok</td><td>$0.01 / MTok</td><td>$0.50 / MTok</td></tr>
</table></body></html>`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(page)),
		Header: http.Header{"Content-Type": []string{"text/html; charset=utf-8"}}, Request: r}, nil
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}
func (b *syncBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.buf.String() }

// The boot race on the project lead's profile (2026-11-05): the pricing page was fetched
// before the account's model list was read, so no Anthropic row named a model
// and every price was missing until the hourly check. The host now re-maps as
// soon as the model list can name the rows, with a receipt; the model list
// arriving is what wakes it.
func TestPricesRemapWhenTheModelListArrivesAfterThePage(t *testing.T) {
	old := pricingInventoryGap
	pricingInventoryGap = 20 * time.Millisecond
	t.Cleanup(func() { pricingInventoryGap = old })
	inventory, page, logs := &lateInventory{}, &anthropicPage{}, &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	host := newPricingHostWithStore(context.Background(), pricing.NewStore(log, &http.Client{Transport: page}, inventory), inventory, log)
	t.Cleanup(host.Close)
	haiku := seam.PricingEstimateRequest{AttemptID: "quote", AccountID: "acct", RouteInstanceID: "route", VendorID: "anthropic",
		VendorModelID: "claude-haiku-5-5", Kind: seam.PricingAPIEquivalent, ServiceTier: "standard",
		Counters: seam.UsageCounters{InputTokens: i64p(1000), OutputTokens: i64p(100), CacheReadTokens: i64p(0), CacheWriteTokens: i64p(0),
			CacheWrite5mTokens: i64p(0), CacheWrite1hTokens: i64p(0)},
		CacheWrite5mTokens: i64p(0), CacheWrite1hTokens: i64p(0), UsageCoverage: "complete"}
	waitFor(t, func() bool {
		status, _ := host.Status(context.Background())
		return snapshotFor(status, "anthropic") != ""
	}, logs.String)
	if quote, _ := host.Quote(context.Background(), haiku); quote.Amount != nil {
		t.Fatalf("priced before the model list was read: %v", *quote.Amount)
	}
	inventory.mu.Lock()
	inventory.identities = []seam.PricingModelIdentity{{VendorID: "anthropic", VendorModelID: "claude-haiku-5-5",
		DisplayName: "Claude Haiku 5.5", ObservationID: "obs-1"}}
	inventory.mu.Unlock()
	inventory.changes.WakeAll()
	waitFor(t, func() bool { quote, _ := host.Quote(context.Background(), haiku); return quote.Amount != nil }, func() string {
		q, _ := host.Quote(context.Background(), haiku)
		return strings.Join(q.MissingCategories, ",") + "\n" + logs.String()
	})
	if quote, _ := host.Quote(context.Background(), haiku); *quote.Amount != "0.00015" || page.fetches != 2 {
		t.Fatalf("amount %v after %d fetches", *quote.Amount, page.fetches)
	}
	if !strings.Contains(logs.String(), `msg="pricing identity mapping refresh due" receipt=true`) ||
		!strings.Contains(logs.String(), "mapped_rate_count=5") {
		t.Fatalf("re-map receipts missing:\n%s", logs.String())
	}
}

func snapshotFor(status seam.PricingStatusReply, vendor string) seam.OpaqueID {
	for _, s := range status.Sources {
		if s.VendorID == vendor && s.State == "available" {
			return s.SnapshotID
		}
	}
	return ""
}

func waitFor(t *testing.T, done func() bool, why func() string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if done() {
			return
		}
	}
	t.Fatalf("condition not reached within 5 s: %s", why())
}

func i64p(n int64) *int64 { return &n }
