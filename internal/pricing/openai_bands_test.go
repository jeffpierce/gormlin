package pricing

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Shapes copied from the live page on 2026-10-21: the HTML ships only the
// short rows plus the "Context length" selector; the long rows come from the
// page's markdown rendition (pricing.md).
const openAIBandedPage = `<html><body>
<astro-island component-url="/_astro/PricingContextSelector.react.X.js" component-export="default" props="{}"><div role="group" aria-label="Context length"><button aria-label="Short: ≤272K input tokens">Short</button><button aria-label="Long: &gt;272K input tokens">Long</button></div></astro-island>
<astro-island component-export="TextTokenPricingTables" props="{&quot;tier&quot;:[0,&quot;standard&quot;],&quot;rows&quot;:[1,[[1,[[0,&quot;gpt-6-luna&quot;],[0,0.1],[0,0.01],[0,0.125],[0,0.5]]],[1,[[0,&quot;gpt-5.5 (&lt;272K context length)&quot;],[0,5],[0,0.5],[0,&quot;-&quot;],[0,30]]],[1,[[0,&quot;gpt-5.4-mini&quot;],[0,0.75],[0,0.075],[0,4.5]]]]]}"></astro-island>
</body></html>`

const openAIBandedMarkdown = `### Standard pricing data

| Model | Short context input | Short context output | Short context cached input | Short context 30m write | Short context 12h write | Long context input | Long context output | Long context cached input | Long context 30m write | Long context 12h write |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gpt-6-luna | $0.10 | $0.50 | $0.01 | $0.125 | $0.25 | $0.20 | $0.75 | $0.02 | $0.25 | $0.50 |
| gpt-5.5 (<272K context length) | $5.00 | $30.00 | $0.50 | - | - | $10.00 | $45.00 | $1.00 | - | - |

Short context: ≤272K input tokens. Long context: >272K input tokens.
`

func bandedSnapshot(t *testing.T, supplement *pageSupplement) *seam.PricingSnapshot {
	t.Helper()
	page, err := parseSource(context.Background(), "openai", []byte(openAIBandedPage), supplement, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := &seam.PricingSnapshot{VendorID: "openai", SourceURL: openAISourceURL, Currency: "USD"}
	for _, item := range page.rates {
		snapshot.Rates = append(snapshot.Rates, item.rate)
	}
	return snapshot
}

func bandedEstimate(snapshot *seam.PricingSnapshot, model string, input int64) calculated {
	output, cached, writes := int64(1000), input/2, int64(0)
	return calculate(seam.PricingEstimateRequest{VendorID: "openai", VendorModelID: model, ServiceTier: "standard",
		Kind: seam.PricingEstimatedAPI, UsageCoverage: "complete", Counters: seam.UsageCounters{InputTokens: &input,
			OutputTokens: &output, CacheReadTokens: &cached, CacheWriteTokens: &writes}}, snapshot)
}

// prices returns input/cache_read/output price per million, or the reason.
func prices(c calculated) map[string]string {
	out := map[string]string{"band": c.band.name}
	for _, component := range c.components {
		switch {
		case component.PricePerMillion != nil:
			out[component.Category] = *component.PricePerMillion + "@" + component.RateSource
		case component.Reason != "":
			out[component.Category] = component.Reason
		}
	}
	return out
}

func TestOpenAIWholeRequestBandsFromPublishedSources(t *testing.T) {
	md := &pageSupplement{url: openAIMarkdownURL, sha256: "test", body: []byte(openAIBandedMarkdown)}
	snapshot := bandedSnapshot(t, md)
	for _, tc := range []struct {
		model                  string
		input                  int64
		band, in, cached, outp string
	}{
		{"gpt-6-luna", 100_000, bandShort, "0.1@published_page", "0.01@published_page", "0.5@published_page"},
		{"gpt-6-luna", 300_000, bandLong, "0.2@published_page_markdown", "0.02@published_page_markdown", "0.75@published_page_markdown"},
		{"gpt-5.5", 50_000, bandShort, "5@published_page", "0.5@published_page", "30@published_page"},
		{"gpt-5.5", 272_000, bandShort, "5@published_page", "0.5@published_page", "30@published_page"},
		{"gpt-5.5", 272_001, bandLong, "10@published_page_markdown", "1@published_page_markdown", "45@published_page_markdown"},
		{"gpt-5.4-mini", 300_000, bandUnbanded, "0.75@published_page", "0.075@published_page", "4.5@published_page"},
	} {
		got := prices(bandedEstimate(snapshot, tc.model, tc.input))
		if got["band"] != tc.band || got["input"] != tc.in || got["cache_read"] != tc.cached || got["output"] != tc.outp {
			t.Errorf("%s at %d = %v", tc.model, tc.input, got)
		}
	}
}

func TestOpenAILongRequestStaysUnpricedWithoutPublishedLongRates(t *testing.T) {
	failed := bandedSnapshot(t, &pageSupplement{url: openAIMarkdownURL, fetchCause: "source_fetch_failed: timeout"})
	got := prices(bandedEstimate(failed, "gpt-6-luna", 300_000))
	if got["band"] != bandLong || got["output"] != "long_context_rate_unavailable" {
		t.Errorf("markdown unavailable: %v", got)
	}
	if got := prices(bandedEstimate(failed, "gpt-5.5", 50_000)); got["output"] != "30@published_page" {
		t.Errorf("short request still priced: %v", got)
	}
	// A snapshot from the pre-band parser holds one unbanded gpt-6-luna rate.
	old := &seam.PricingSnapshot{VendorID: "openai", SourceURL: openAISourceURL, Currency: "USD"}
	for _, rate := range failed.Rates {
		if rate.VendorModelID == "gpt-6-luna" {
			rate.ContextBand, rate.ContextMaxExclusive = "", nil
			old.Rates = append(old.Rates, rate)
		}
	}
	if got := prices(bandedEstimate(old, "gpt-6-luna", 300_000)); got["output"] != "long_context_band_missing_from_snapshot" {
		t.Errorf("old snapshot above documented tier: %v", got)
	}
}
