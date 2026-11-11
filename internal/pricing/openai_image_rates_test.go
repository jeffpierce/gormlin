package pricing

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The image-token tables of OpenAI's pricing page Markdown as published
// 2026-11-10: the Standard table, then the Batch table at half the rates.
const imageTokenTables = `Speed

Standard

### Grouped Pricing Table data

| Model | Modality | Input | Output | Cached input |
| --- | --- | --- | --- | --- |
| gpt-image-2.6-sunburst | Image | $8.00 | $30.00 | $2.00 |
| gpt-image-2.6-sunburst | Text | $5.00 | - | $1.25 |
| gpt-image-2.6-flare | Image | $8.00 | $30.00 | $2.00 |
| gpt-image-2.6-flare | Text | $5.00 | - | $1.25 |

Batch
### Grouped Pricing Table data

| Model | Modality | Input | Output | Cached input |
| --- | --- | --- | --- | --- |
| gpt-image-2.6-sunburst | Image | $4.00 | $15.00 | $1.00 |
| gpt-image-2.6-sunburst | Text | $2.50 | - | $0.625 |
`

// A turn whose image tool reported its tokens is priced from them at the
// image model's published rates. Before this, every gpt-image-2.6 image was
// named unpriced: OpenAI publishes no per-image price for those models.
func TestHostedImagePricedFromReportedTokens(t *testing.T) {
	rates, cause := openAIImageToolRates(&pageSupplement{url: openAIMarkdownURL, body: []byte(imageTokenTables)})
	if cause != "" || len(rates) != 12 {
		t.Fatalf("rates = %d, cause %q", len(rates), cause)
	}
	snapshot := bandedSnapshot(t, nil)
	snapshot.Rates = append(snapshot.Rates, rates...)
	if rate := imageToolRate(snapshot, "gpt-image-2.6-sunburst", "image_tool_image_output"); rate == nil || *rate.PricePerMillion != "30" {
		t.Fatalf("the Standard image output rate was not read: %+v", rate)
	}
	if rate := imageToolRate(snapshot, "gpt-image-2.6-sunburst", "image_tool_text_output"); rate != nil {
		t.Fatalf("a dash is not a price: %+v", rate)
	}

	input, output, cached, writes := int64(1200), int64(90), int64(0), int64(0)
	result := calculate(seam.PricingEstimateRequest{VendorID: "openai", VendorModelID: "gpt-6-luna", ServiceTier: "standard",
		Kind: seam.PricingEstimatedAPI, UsageCoverage: "complete", Counters: seam.UsageCounters{InputTokens: &input,
			OutputTokens: &output, CacheReadTokens: &cached, CacheWriteTokens: &writes},
		GeneratedImages: &seam.PricingGeneratedImages{
			Images: map[string]int64{"gpt-image-2.6-sunburst:medium:1024x1024": 1},
			ToolTokens: map[string]int64{"gpt-image-2.6-sunburst:text_input": 400, "gpt-image-2.6-sunburst:cached_text_input": 100,
				"gpt-image-2.6-sunburst:image_output": 2000}}}, snapshot)
	amounts := map[string]string{}
	for _, c := range result.components {
		if c.Amount != nil {
			amounts[c.Category] = *c.Amount
		}
		if c.Category == "image_generation_output" || c.Category == "image_generation_prompt" {
			t.Fatalf("an image priced by its tokens is still named unpriced: %+v", c)
		}
	}
	// 300 uncached text x $5/M, 100 cached text x $1.25/M, 2000 image output x $30/M.
	if amounts["image_generation_text_input"] != "0.0015" || amounts["image_generation_cached_text_input"] != "0.000125" ||
		amounts["image_generation_image_output"] != "0.06" {
		t.Fatalf("image tool amounts = %v", amounts)
	}
	// Chat tokens 0.000165, as in TestGeneratedImagePricedFromPublishedTable, plus 0.061625.
	if !result.complete || result.subtotal == nil || *result.subtotal != "0.06179" {
		t.Fatalf("complete=%v subtotal=%v missing=%v", result.complete, result.subtotal, result.missing)
	}

	// With no rates in the snapshot the tokens are named unpriced, never zero.
	bare := calculate(seam.PricingEstimateRequest{VendorID: "openai", VendorModelID: "gpt-6-luna", ServiceTier: "standard",
		Kind: seam.PricingEstimatedAPI, UsageCoverage: "complete", Counters: seam.UsageCounters{InputTokens: &input,
			OutputTokens: &output, CacheReadTokens: &cached, CacheWriteTokens: &writes},
		GeneratedImages: &seam.PricingGeneratedImages{ToolTokens: map[string]int64{"gpt-image-2.6-sunburst:image_output": 2000}}}, bandedSnapshot(t, nil))
	if bare.complete || len(bare.missing) == 0 {
		t.Fatalf("tokens with no published rate were not named: complete=%v missing=%v", bare.complete, bare.missing)
	}
}

func TestImageTokenTableProblemsAreNamed(t *testing.T) {
	if _, cause := openAIImageToolRates(nil); cause != "markdown_pricing_page_unavailable" {
		t.Fatalf("cause = %q", cause)
	}
	if _, cause := openAIImageToolRates(&pageSupplement{body: []byte("# Pricing\n\nNo tables.\n")}); cause != "image_token_table_not_found" {
		t.Fatalf("cause = %q", cause)
	}
}
