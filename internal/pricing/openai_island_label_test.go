package pricing

import (
	"context"
	"os"
	"testing"
)

// The excerpt is the four TextTokenPricingTables islands from the published
// page as fetched on 2026-11-13. Deprecated rows there carry their label as
// {"label":[0,"gpt-5.4-nano"],"deprecated":[0,true]} instead of a string.
func TestOpenAIIslandRowsWithLabelObjectsParse(t *testing.T) {
	body, err := os.ReadFile("testdata/openai_text_token_islands.html")
	if err != nil {
		t.Fatal(err)
	}
	page, err := parseSource(context.Background(), "openai", body, nil, nil)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	models := map[string]map[string]bool{}
	rates := map[string]parsedRate{}
	for _, r := range page.rates {
		if models[r.rate.ServiceTier] == nil {
			models[r.rate.ServiceTier] = map[string]bool{}
		}
		models[r.rate.ServiceTier][r.identityKey] = true
		rates[r.identityKey+"|"+r.rate.ServiceTier+"|"+r.rate.Category] = r
	}
	for tier, want := range map[string]int{"standard": 27, "batch": 27, "fast": 20, "ultrafast": 2} {
		if got := len(models[tier]); got != want {
			t.Errorf("tier %s: %d models, want %d", tier, got, want)
		}
	}
	for key, want := range map[string]string{
		"gpt-5.4-nano|standard|input": "0.2", "gpt-5.4-nano|standard|cache_read": "0.02", "gpt-5.4-nano|standard|output": "1.25",
		"gpt-5-pro|batch|input": "7.5", "gpt-5-pro|batch|output": "60", "o3|fast|output": "14",
		"gpt-6-astra|standard|input": "10", "gpt-6-astra|standard|cache_write": "12.5", "gpt-6-astra|standard|output": "50",
	} {
		r, ok := rates[key]
		if !ok || !r.rate.Available || r.rate.PricePerMillion == nil || *r.rate.PricePerMillion != want {
			t.Errorf("%s = %+v, want %s", key, r.rate, want)
		}
	}
	for _, key := range []string{"gpt-5.4-nano|standard|cache_write", "gpt-5-pro|batch|cache_read"} {
		if r, ok := rates[key]; !ok || r.rate.Available {
			t.Errorf("%s should be published as unavailable: %+v", key, r.rate)
		}
	}
	if name := rates["gpt-5.4-nano|standard|input"].rate.ModelDisplayName; name != "gpt-5.4-nano" {
		t.Errorf("display name = %q", name)
	}
}
