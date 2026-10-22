package pricing

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The shape of Google's pricing page for an image model (read 2026-10-21):
// the Output price cell carries a text-and-thinking rate, an "(images)" rate
// and per-image equivalents. Gemini 2.5 Flash Image publishes only a
// per-image equivalent in the table.
const geminiImagePricingPage = `<html><body>
<div class="heading-group"><h2>Gemini 3.1 Flash Image</h2><code>gemini-3.1-flash-image</code></div>
<h3>Standard</h3>
<table><tr><th></th><th>Free Tier</th><th>Paid Tier, per 1M tokens in USD</th></tr>
<tr><td>Input price</td><td>Not available</td><td>$0.50 (text/image)</td></tr>
<tr><td>Output price</td><td>Not available</td><td>$3 (text and thinking)<br>$60.00 (images)<br>Equivalent to $0.045 per 0.5K image*</td></tr>
</table>
<div class="heading-group"><h2>Gemini 2.5 Flash Image</h2><code>gemini-2.5-flash-image</code></div>
<h3>Standard</h3>
<table><tr><th></th><th>Free Tier</th><th>Paid Tier, per 1M tokens in USD</th></tr>
<tr><td>Input price</td><td>Not available</td><td>$0.30 (text / image)</td></tr>
<tr><td>Output price</td><td>Not available</td><td>$0.039 per image*</td></tr>
</table></body></html>`

func geminiImageSnapshot(t *testing.T) *seam.PricingSnapshot {
	t.Helper()
	doc, err := parseDocument([]byte(geminiImagePricingPage))
	if err != nil {
		t.Fatal(err)
	}
	page, err := parseGeminiPage(doc, time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := &seam.PricingSnapshot{VendorID: "gemini", Currency: "USD"}
	for _, item := range page.rates {
		item.rate.VendorModelID = item.identityKey
		snapshot.Rates = append(snapshot.Rates, item.rate)
	}
	return snapshot
}

func geminiImageEstimate(snapshot *seam.PricingSnapshot, model string) calculated {
	input, output, cached, writes, image := int64(100), int64(1490), int64(0), int64(0), int64(1290)
	return calculate(seam.PricingEstimateRequest{VendorID: "gemini", VendorModelID: model, ServiceTier: "standard",
		Kind: seam.PricingEstimatedAPI, UsageCoverage: "complete", Counters: seam.UsageCounters{InputTokens: &input,
			OutputTokens: &output, CacheReadTokens: &cached, CacheWriteTokens: &writes},
		GeneratedImages: &seam.PricingGeneratedImages{ImageOutputTokens: &image}}, snapshot)
}

// An image model's IMAGE-modality tokens are taken out of the text-rate output
// and priced at the published image rate; without a published image rate they
// are a named unpriced component and never enter the subtotal at the text rate.
func TestGeminiImageTokensPricedApartFromText(t *testing.T) {
	snapshot := geminiImageSnapshot(t)
	priced := geminiImageEstimate(snapshot, "gemini-3.1-flash-image")
	got := map[string]seam.PricingComponent{}
	for _, c := range priced.components {
		got[c.Category] = c
	}
	text, image := got["output"], got["image_output"]
	if text.ObservedTokens == nil || *text.ObservedTokens != 200 || text.Amount == nil || *text.Amount != "0.0006" {
		t.Fatalf("text output must exclude the 1290 image tokens and use $3/M: %+v", text)
	}
	if image.ObservedTokens == nil || *image.ObservedTokens != 1290 || image.Amount == nil || *image.Amount != "0.0774" ||
		image.PricePerMillion == nil || *image.PricePerMillion != "60" {
		t.Fatalf("image tokens must use the published $60/M image rate: amount=%v rate=%v tokens=%v", deref(image.Amount), deref(image.PricePerMillion), *image.ObservedTokens)
	}
	// 100 x $0.50/M + 0.0006 + 0.0774
	if !priced.complete || priced.subtotal == nil || *priced.subtotal != "0.07805" {
		t.Fatalf("subtotal %v complete %v missing %v", deref(priced.subtotal), priced.complete, priced.missing)
	}

	unpublished := geminiImageEstimate(snapshot, "gemini-2.5-flash-image")
	for _, c := range unpublished.components {
		if c.Category == "image_output" && (c.Amount != nil || c.Coverage != "unpriced" || c.Reason == "") {
			t.Fatalf("an unpublished image rate must be named, not valued: %+v", c)
		}
		if c.Category == "output" && c.ObservedTokens != nil && *c.ObservedTokens != 200 {
			t.Fatalf("image tokens leaked into the text-rate output: %+v", c)
		}
	}
	if unpublished.complete {
		t.Fatalf("an unpriced image must leave the estimate partial: %v", unpublished.missing)
	}
	t.Logf("gemini-3.1-flash-image subtotal %s; gemini-2.5-flash-image missing %v", *priced.subtotal, unpublished.missing)
}

func deref(value *string) string {
	if value == nil {
		return "<nil>"
	}
	return *value
}
