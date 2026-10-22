package pricing

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A gpt-6-luna turn that generated one medium 1024x1024 image with OpenAI's
// hosted tool: the chat tokens price from the snapshot, the image from the
// published per-image table, and the image model's unreported prompt tokens
// make the estimate partial by name rather than silently complete.
func TestGeneratedImagePricedFromPublishedTable(t *testing.T) {
	snapshot := bandedSnapshot(t, nil)
	input, output, cached, writes := int64(1200), int64(90), int64(0), int64(0)
	result := calculate(seam.PricingEstimateRequest{VendorID: "openai", VendorModelID: "gpt-6-luna", ServiceTier: "standard",
		Kind: seam.PricingEstimatedAPI, UsageCoverage: "complete", Counters: seam.UsageCounters{InputTokens: &input,
			OutputTokens: &output, CacheReadTokens: &cached, CacheWriteTokens: &writes},
		GeneratedImages: &seam.PricingGeneratedImages{Images: map[string]int64{"gpt-image-2:medium:1024x1024": 1, "gpt-image-2:high:2048x1152": 1}}}, snapshot)
	var image, unpublished, prompt *seam.PricingComponent
	for i := range result.components {
		c := &result.components[i]
		switch {
		case c.Category == "image_generation_output" && c.Amount != nil:
			image = c
		case c.Category == "image_generation_output":
			unpublished = c
		case c.Category == "image_generation_prompt":
			prompt = c
		}
	}
	if image == nil || *image.Amount != "0.053" || *image.UnitPrice != "0.053" || image.Units == nil || *image.Units != 1 ||
		image.RateSourceURL != imagePriceSourceURL {
		t.Fatalf("medium square image: %+v", image)
	}
	if unpublished == nil || unpublished.Coverage != "unpriced" || !strings.Contains(unpublished.Reason, "2048x1152") {
		t.Fatalf("an unpublished size must be named, not zero: %+v", unpublished)
	}
	if prompt == nil || prompt.Reason != "image_model_prompt_tokens_not_reported_by_openai" {
		t.Fatalf("unreported image prompt tokens must be named: %+v", prompt)
	}
	// Chat tokens: 1200 x $0.10/M + 90 x $0.50/M = 0.000165; plus the image.
	if result.complete || result.subtotal == nil || *result.subtotal != "0.053165" {
		t.Fatalf("subtotal/coverage: complete=%v subtotal=%v missing=%v", result.complete, result.subtotal, result.missing)
	}
	want := map[string]bool{"image_generation_output_unpriced": false, "image_generation_prompt_tokens_unreported": false}
	for _, missing := range result.missing {
		if _, ok := want[missing]; ok {
			want[missing] = true
		}
	}
	for name, seen := range want {
		if !seen {
			t.Fatalf("missing category %s not reported: %v", name, result.missing)
		}
	}
}
