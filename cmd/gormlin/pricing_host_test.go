package main

import (
	"context"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/pricing"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagevaluation"
)

func TestStartupPricingRefreshRevaluesCapturedHaikuAndLunaUsage(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "pricing.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range pricing.Migration().SQL {
		if _, err = tx.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	transport := &pricingFixtureTransport{started: make(chan string, 4), release: make(chan struct{}, 4)}
	store := pricing.NewStore(db, nil, &http.Client{Transport: transport}, fixtureInventory{})
	host := newPricingHostWithStore(ctx, store, slog.Default())
	defer host.Close()
	views := recordedCostFixtures()
	valuator := usagevaluation.New(nil, host, usagevaluation.DefaultComparisonTier)

	firstSource := receiveRefresh(t, transport.started)
	initial, err := valuator.ValueCapturedAttempts(ctx, views)
	if err != nil || len(initial.Attempts) != 15 {
		t.Fatalf("pre-refresh valuation count=%d err=%v", len(initial.Attempts), err)
	}
	initialByID := make(map[seam.OpaqueID]seam.PricingEstimate, len(initial.Attempts))
	for _, item := range initial.Attempts {
		if item.Estimate == nil || item.Estimate.SnapshotID != "" || item.Estimate.Amount != nil || !hasPricingReason(item.Estimate.MissingCategories, "no_successful_pricing_snapshot") {
			t.Fatalf("pre-refresh attempt %q was not honestly unpriced: %+v", item.AttemptID, item)
		}
		initialByID[item.AttemptID] = *item.Estimate
	}
	// Startup refreshes every official source: OpenAI, Anthropic, Gemini and
	// Ollama. Each must be fetched once; none may be left not_observed.
	seen := map[string]bool{firstSource: true}
	transport.release <- struct{}{}
	for range 3 {
		source := receiveRefresh(t, transport.started)
		if seen[source] {
			t.Fatalf("pricing host refreshed one source twice: %q", source)
		}
		seen[source] = true
		transport.release <- struct{}{}
	}
	waitAllSources(t, host)

	updated, err := valuator.ValueCapturedAttempts(ctx, views)
	if err != nil || len(updated.Attempts) != 15 {
		t.Fatalf("post-refresh valuation count=%d err=%v", len(updated.Attempts), err)
	}
	sums := map[string]*big.Rat{"claude-haiku-5-5": new(big.Rat), "gpt-6-luna": new(big.Rat)}
	counts := map[string]int{}
	for _, item := range updated.Attempts {
		if item.Estimate == nil || item.Estimate.Amount == nil || item.Estimate.Coverage != "complete" || item.Estimate.SnapshotID == "" {
			if item.Estimate == nil {
				t.Fatalf("refreshed attempt %q has no estimate: %+v", item.AttemptID, item)
			}
			t.Fatalf("refreshed attempt %q estimate incomplete: coverage=%s missing=%v components=%+v", item.AttemptID, item.Estimate.Coverage, item.Estimate.MissingCategories, item.Estimate.Components)
		}
		model := item.Estimate.VendorModelID
		if _, ok := sums[model]; !ok {
			t.Fatalf("unexpected model or malformed amount: %+v", item.Estimate)
		}
		if original := initialByID[item.AttemptID]; item.Estimate.OriginalEstimateID != original.EstimateID {
			t.Fatalf("attempt %q did not preserve its original estimate link: got %q want %q", item.AttemptID, item.Estimate.OriginalEstimateID, original.EstimateID)
		}
		if model == "claude-haiku-5-5" && (item.Estimate.ModelDisplayName != "Claude Haiku 5.5" || item.Estimate.ModelObservationID == "") {
			t.Fatalf("Anthropic estimate did not recover its exact inventory identity: %+v", item.Estimate)
		}
		amount, valid := new(big.Rat).SetString(*item.Estimate.Amount)
		if !valid {
			t.Fatalf("invalid amount for model %s: %q", model, *item.Estimate.Amount)
		}
		sums[model].Add(sums[model], amount)
		counts[model]++
	}
	if counts["claude-haiku-5-5"] != 10 || counts["gpt-6-luna"] != 5 || sums["claude-haiku-5-5"].Sign() <= 0 || sums["gpt-6-luna"].Sign() <= 0 {
		t.Fatalf("full-window model totals lost selection history: counts=%v sums=%v", counts, sums)
	}
}

func receiveRefresh(t *testing.T, started <-chan string) string {
	t.Helper()
	select {
	case host := <-started:
		return host
	case <-time.After(5 * time.Second):
		t.Fatal("pricing host did not start its automatic official-source refresh")
		return ""
	}
}

// waitAllSources requires every vendor the host lists to be available. A
// source still not_observed after startup is a failure, not an omission.
func waitAllSources(t *testing.T, host *pricingHost) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last []string
	for time.Now().Before(deadline) {
		status, err := host.Status(context.Background())
		available := 0
		last = last[:0]
		for _, source := range status.Sources {
			last = append(last, source.VendorID+"="+source.State+" "+source.FailureCode)
			if source.State == "available" {
				available++
			}
		}
		if err == nil && len(status.Sources) == 4 && available == 4 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("automatic pricing refresh did not publish every source; last status: %v", last)
}

func hasPricingReason(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

type pricingFixtureTransport struct {
	started chan string
	release chan struct{}
}

func (r *pricingFixtureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if strings.HasSuffix(request.URL.Path, ".md") {
		// The OpenAI refresh also reads the pricing page's markdown rendition
		// (its long-context prices). This fixture has none; a 404 leaves only
		// long-context requests unpriced, and every fixture turn is short.
		return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{"Content-Type": []string{"text/plain"}},
			Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
	}
	r.started <- request.URL.Host
	select {
	case <-request.Context().Done():
		return nil, request.Context().Err()
	case <-r.release:
	}
	body := openAIPriceFixture
	switch {
	case strings.Contains(request.URL.Host, "claude"):
		body = anthropicPriceFixture
	case strings.Contains(request.URL.Host, "ai.google.dev"):
		body = geminiPriceFixture
	case strings.Contains(request.URL.Host, "ollama.com"):
		body = ollamaPriceFixture
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/html"}},
		Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

type fixtureInventory struct{}

func (fixtureInventory) ExactPricingIdentities(_ context.Context, vendor string) ([]seam.PricingModelIdentity, error) {
	switch vendor {
	case "anthropic":
		return []seam.PricingModelIdentity{{VendorID: vendor, VendorModelID: "claude-haiku-5-5", DisplayName: "Claude Haiku 5.5", ObservationID: "haiku-fixture", DocumentationURL: "https://platform.claude.com/docs/en/about-claude/models"}}, nil
	case "openai":
		return []seam.PricingModelIdentity{{VendorID: vendor, VendorModelID: "gpt-6-luna", DisplayName: "gpt-6-luna", ObservationID: "luna-fixture"}}, nil
	default:
		return nil, nil
	}
}

const anthropicPriceFixture = `<h2>Model pricing</h2><table><tr><th>Name</th><th>Input</th><th>Output</th><th>5m write</th><th>1h write</th><th>Cache hit</th></tr><tr><td><a href="/docs/en/about-claude/models">Claude Haiku 5.5</a></td><td>$0.10</td><td>$0.50</td><td>$0.125</td><td>$0.20</td><td>$0.01</td></tr></table>`
const openAIPriceFixture = `<div data-content-switcher-root data-content-switcher-initial="Standard"><table><tr><th></th><th>Short context</th><th></th><th></th><th></th><th>Long context</th><th></th><th></th><th></th></tr><tr><th>Model</th><th>Input</th><th>Cache read</th><th>Cache write</th><th>Output</th><th>Input</th><th>Cache read</th><th>Cache write</th><th>Output</th></tr><tr><td>All models</td><td>-</td><td>-</td><td>-</td><td>-</td><td>-</td><td>-</td><td>-</td><td>-</td></tr></table><astro-island component-export="TextTokenPricingTables" props="{&quot;tier&quot;:&quot;standard&quot;,&quot;rows&quot;:[0,[[0,[&quot;gpt-6-luna&quot;,0.1,0.01,0.125,0.5]]]]}"></astro-island></div>`

// Same shape as Google's pricing page (heading group, Standard table).
const geminiPriceFixture = `<html><body><div class="heading-group"><h2>Gemini 3.1 Flash Image</h2><code>gemini-3.1-flash-image</code></div>
<h3>Standard</h3>
<table><tr><th></th><th>Free Tier</th><th>Paid Tier, per 1M tokens in USD</th></tr>
<tr><td>Input price</td><td>Not available</td><td>$0.50 (text/image)</td></tr>
<tr><td>Output price</td><td>Not available</td><td>$3 (text and thinking)<br>$60.00 (images)<br>Equivalent to $0.045 per 0.5K image*</td></tr>
</table></body></html>`

// Same shape as ollama.com/pricing: the off-peak sentence and one table of
// /library/ links with Input, Cached input and Output columns.
const ollamaPriceFixture = `<html><body><p>Off-peak pricing apply outside 12:00 and 18:00 UTC on weekdays and all day on weekends.</p>
<table><tr><th>Model</th><th>Input</th><th>Cached input</th><th>Output</th></tr>
<tr><td><a href="/library/glm-5.3">glm-5.3</a></td><td>$0.60</td><td>$0.11</td><td>$2.20</td></tr>
<tr><td><a href="/library/glm-5.3">glm-5.3 (Off-Peak)</a></td><td>$0.30</td><td>$0.06</td><td>$1.10</td></tr>
</table></body></html>`

type recordedCounters struct {
	model, vendor                                string
	input, output, read, write5m, write1h, write int64
}

func recordedCostFixtures() []seam.UsageAttemptView {
	rows := []recordedCounters{
		{"claude-haiku-5-5", "anthropic", 23392, 288, 0, 22981, 0, 22981},
		{"claude-haiku-5-5", "anthropic", 24201, 105, 22981, 1218, 0, 1218},
		{"claude-haiku-5-5", "anthropic", 24352, 337, 24199, 151, 0, 151},
		{"claude-haiku-5-5", "anthropic", 24734, 260, 24350, 382, 0, 382},
		{"claude-haiku-5-5", "anthropic", 25057, 249, 24732, 323, 0, 323},
		{"claude-haiku-5-5", "anthropic", 25980, 92, 25055, 923, 0, 923},
		{"claude-haiku-5-5", "anthropic", 26520, 147, 25978, 540, 0, 540},
		{"claude-haiku-5-5", "anthropic", 27354, 312, 26518, 834, 0, 834},
		{"claude-haiku-5-5", "anthropic", 75722, 277, 0, 37719, 0, 37719},
		{"claude-haiku-5-5", "anthropic", 78213, 193, 37719, 1388, 0, 1388},
		{"gpt-6-luna", "openai", 17048, 121, 0, 0, 0, 17045},
		{"gpt-6-luna", "openai", 17331, 123, 17045, 0, 0, 283},
		{"gpt-6-luna", "openai", 17606, 27, 17328, 0, 0, 275},
		{"gpt-6-luna", "openai", 17988, 22, 17603, 0, 0, 382},
		{"gpt-6-luna", "openai", 21848, 466, 17985, 0, 0, 3860},
	}
	views := make([]seam.UsageAttemptView, 0, len(rows))
	for i, row := range rows {
		input, output, read, write5, write1 := row.input, row.output, row.read, row.write5m, row.write1h
		cacheWrites := row.write
		id, account, route := seam.OpaqueID("attempt-"+strconv.Itoa(i)), seam.OpaqueID("account-"+row.vendor), seam.OpaqueID("route-"+row.vendor)
		tier := "default"
		routeType := seam.OpaqueID("RT-OPENAI-API-HTTP")
		meta := seam.UsageBindingMetadata{VendorID: row.vendor, IntendedClass: "metered-api"}
		if row.vendor == "anthropic" {
			tier, routeType = "standard", "RT-ANTHROPIC-API-MESSAGES"
			meta.VendorID = seam.ProviderVendorAnthropic
			cacheWrites = row.write
		} else {
			meta.VendorID = seam.ProviderVendorOpenAI
		}
		counters := seam.UsageCounters{InputTokens: &input, OutputTokens: &output, CacheReadTokens: &read, CacheWriteTokens: &cacheWrites,
			CacheWrite5mTokens: &write5, CacheWrite1hTokens: &write1}
		views = append(views, seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: id, Metadata: meta,
			SelectedBinding: seam.BindingCoordinate{AccountID: account, RouteInstanceID: route, RouteTypeID: routeType, VendorModelID: row.model}},
			Counters: counters, Coverage: "complete", LastObservation: &seam.UsageObservation{ObservedServiceTier: tier}})
	}
	return views
}
