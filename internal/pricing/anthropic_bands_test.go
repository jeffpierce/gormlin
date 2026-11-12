package pricing

import (
	"context"
	"os"
	"strconv"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The fixture is the "Model pricing" table cut verbatim from Anthropic's
// pricing page (fetched 2026-11-11). Haiku 5.5 is a rowspan=2 row: one row
// for prompts up to 100,000 tokens and one for prompts over 100,000 tokens.

const (
	anthropicBandFixture = "testdata/anthropic_haiku_bands.html"
	anthropicHaiku       = "claude-haiku-5-5"
	anthropicSonnet      = "claude-sonnet-5-5"
)

var anthropicCategories = []string{"input", "output", "cache_read", "cache_write_5m", "cache_write_1h"}

// anthropicBandedSnapshot parses the real fixture markup and maps identities
// through mapPricingIdentities, the same path a refresh uses, with a fake
// inventory standing in for the host's model inventory.
func anthropicBandedSnapshot(t *testing.T) *seam.PricingSnapshot {
	t.Helper()
	body, err := os.ReadFile(anthropicBandFixture)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := parseDocument(body)
	if err != nil {
		t.Fatal(err)
	}
	page, err := parseAnthropicPage(doc)
	if err != nil {
		t.Fatal(err)
	}
	inventory := fakeAnthropicInventory{
		{VendorID: "anthropic", VendorModelID: anthropicHaiku, DisplayName: "Claude Haiku 5.5", ObservationID: "obs-haiku-5-5"},
		{VendorID: "anthropic", VendorModelID: anthropicSonnet, DisplayName: "Claude Sonnet 5.5", ObservationID: "obs-sonnet-5-5"},
	}
	mapPricingIdentities(context.Background(), "anthropic", page.rates, inventory)
	snapshot := &seam.PricingSnapshot{VendorID: "anthropic", SourceURL: anthropicBandFixture, Currency: "USD"}
	for _, item := range page.rates {
		snapshot.Rates = append(snapshot.Rates, item.rate)
	}
	return snapshot
}

type fakeAnthropicInventory []seam.PricingModelIdentity

func (f fakeAnthropicInventory) ExactPricingIdentities(context.Context, string) ([]seam.PricingModelIdentity, error) {
	return f, nil
}

// anthropicRows returns the standard-tier rows for one model and category:
// the "up to" row (max 100001) and the "over" row (min 100001).
func anthropicRows(t *testing.T, snapshot *seam.PricingSnapshot, model, category string) (up, over *seam.PricingRate) {
	t.Helper()
	count := 0
	for i := range snapshot.Rates {
		rate := &snapshot.Rates[i]
		if rate.VendorModelID != model || rate.ServiceTier != "standard" || rate.Category != category {
			continue
		}
		count++
		switch {
		case rate.ContextMaxExclusive != nil && *rate.ContextMaxExclusive == 100001 && rate.ContextMinInclusive == nil:
			up = rate
		case rate.ContextMinInclusive != nil && *rate.ContextMinInclusive == 100001 && rate.ContextMaxExclusive == nil:
			over = rate
		default:
			t.Errorf("%s %s: unexpected bounds %+v", model, category, rate)
		}
	}
	if count != 2 || up == nil || over == nil {
		t.Fatalf("%s %s: want one up-to and one over row, found %d rows", model, category, count)
	}
	return up, over
}

func TestAnthropicHaikuBandsFromPublishedPage(t *testing.T) {
	snapshot := anthropicBandedSnapshot(t)
	for _, category := range anthropicCategories {
		up, over := anthropicRows(t, snapshot, anthropicHaiku, category)
		if up.PricePerMillion == nil || over.PricePerMillion == nil || !up.Available || !over.Available {
			t.Fatalf("%s: a band row has no price: up=%+v over=%+v", category, up, over)
		}
		upValue, errUp := strconv.ParseFloat(*up.PricePerMillion, 64)
		overValue, errOver := strconv.ParseFloat(*over.PricePerMillion, 64)
		if errUp != nil || errOver != nil || overValue <= upValue {
			t.Errorf("%s: over price %s is not above up-to price %s", category, *over.PricePerMillion, *up.PricePerMillion)
		}
		t.Logf("haiku 5.5 %-15s up to 100,000 tokens: $%s/MTok   over 100,000 tokens: $%s/MTok",
			category, *up.PricePerMillion, *over.PricePerMillion)
	}
	for _, category := range anthropicCategories {
		count := 0
		for i := range snapshot.Rates {
			rate := &snapshot.Rates[i]
			if rate.VendorModelID != anthropicSonnet || rate.ServiceTier != "standard" || rate.Category != category {
				continue
			}
			count++
			if rate.ContextBand != "" || rate.ContextMinInclusive != nil || rate.ContextMaxExclusive != nil {
				t.Errorf("sonnet 5.5 %s carries a size band: %+v", category, rate)
			}
		}
		if count != 1 {
			t.Errorf("sonnet 5.5 %s: want one unbanded row, found %d", category, count)
		}
	}
}

func anthropicEstimate(snapshot *seam.PricingSnapshot, input, cacheRead, write5m, write1h int64) calculated {
	output := int64(1000)
	writes := write5m + write1h
	return calculate(seam.PricingEstimateRequest{VendorID: "anthropic", VendorModelID: anthropicHaiku, ServiceTier: "standard",
		ModelDisplayName: "Claude Haiku 5.5", ModelObservationID: "obs-haiku-5-5",
		Kind: seam.PricingEstimatedAPI, UsageCoverage: "complete", Counters: seam.UsageCounters{InputTokens: &input,
			OutputTokens: &output, CacheReadTokens: &cacheRead, CacheWriteTokens: &writes},
		CacheWrite5mTokens: &write5m, CacheWrite1hTokens: &write1h}, snapshot)
}

// anthropicPrices returns the band name and each category's per-million price
// (or the reason no price applied).
func anthropicPrices(c calculated) map[string]string {
	out := map[string]string{"band": c.band.name}
	for _, component := range c.components {
		switch {
		case component.PricePerMillion != nil:
			out[component.Category] = *component.PricePerMillion
		case component.Reason != "":
			out[component.Category] = component.Reason
		}
	}
	return out
}

func TestAnthropicRequestPricedAtItsOwnPromptLengthBand(t *testing.T) {
	snapshot := anthropicBandedSnapshot(t)
	// Prices as the calculator renders them (trailing zeros dropped). A
	// category with no tokens in the request is not priced at all.
	upTo := map[string]string{"input": "0.1", "output": "0.5", "cache_read": "0.01", "cache_write_5m": "0.125", "cache_write_1h": "0.2"}
	over := map[string]string{"input": "0.5", "output": "2.5", "cache_read": "0.05", "cache_write_5m": "0.625", "cache_write_1h": "1"}
	only := func(keep []string, from map[string]string) map[string]string {
		out := map[string]string{}
		for _, category := range keep {
			out[category] = from[category]
		}
		return out
	}
	noCache := []string{"input", "output"}
	withReads := []string{"input", "output", "cache_read"}
	for _, tc := range []struct {
		name                               string
		input, cacheRead, write5m, write1h int64
		band                               string
		want                               map[string]string
	}{
		{"90k input, no cache", 90_000, 0, 0, 0, "up_to_100,000", only(noCache, upTo)},
		{"100k input is still up to 100,000", 100_000, 0, 0, 0, "up_to_100,000", only(noCache, upTo)},
		{"100,001 input is over 100,000", 100_001, 0, 0, 0, "over_100,000", only(noCache, over)},
		{"150k input, no cache", 150_000, 0, 0, 0, "over_100,000", only(noCache, over)},
		{"150k input, 120k cache reads", 150_000, 120_000, 0, 0, "over_100,000", only(withReads, over)},
		{"150k input, 100k reads, 20k 5m and 10k 1h writes", 150_000, 100_000, 20_000, 10_000, "over_100,000", over},
	} {
		got := anthropicPrices(anthropicEstimate(snapshot, tc.input, tc.cacheRead, tc.write5m, tc.write1h))
		if got["band"] != tc.band {
			t.Errorf("%s: band %q, want %q (%v)", tc.name, got["band"], tc.band, got)
		}
		for category, price := range tc.want {
			if got[category] != price {
				t.Errorf("%s: %s priced %q, want %s (%v)", tc.name, category, got[category], price, got)
			}
		}
	}
}
