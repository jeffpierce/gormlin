package pricing

import (
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenAI bills a hosted image_generation call apart from the chat model's
// tokens, and the Responses usage object does not report it. Gormlin prices
// each image from OpenAI's published per-image output table (image generation
// guide, "Calculating costs", read 2026-10-21) by the image model it pinned,
// the quality and the size the output item reported. The table covers image
// OUTPUT only ("You should still account for text and image input tokens"):
// the image model's prompt tokens are billed but never reported, so every
// estimate with a hosted image is partially priced, by name. The guide's
// calculator accepts only supported dimensions; 1254x1254 is invalid because
// both dimensions must be multiples of 16. Responses image_generation_call
// reports returned size but no image output token count, so an unlisted size
// cannot be priced from its pixel dimensions.
const (
	imagePriceSource    = "openai_image_generation_guide_2026_10_21"
	imagePriceSourceURL = "https://developers.openai.com/api/docs/guides/image-generation"
	// Partial images: "each partial image will incur an additional 100 image
	// output tokens", at the image model's image-output token rate (OpenAI
	// pricing page, image models table, read 2026-10-21).
	partialImageTokens = 100
)

// publishedImagePrices is USD per image: generator -> quality -> size. GPT
// Image 2's three listed dimensions and quality rates come from OpenAI's
// image generation guide, "Calculating costs" (URL in imagePriceSourceURL).
var publishedImagePrices = map[string]map[string]map[string]string{
	"gpt-image-2": {
		"low":    {"1024x1024": "0.006", "1024x1536": "0.005", "1536x1024": "0.005"},
		"medium": {"1024x1024": "0.053", "1024x1536": "0.041", "1536x1024": "0.041"},
		"high":   {"1024x1024": "0.211", "1024x1536": "0.165", "1536x1024": "0.165"},
	},
	"gpt-image-1.5": {
		"low":    {"1024x1024": "0.009", "1024x1536": "0.013", "1536x1024": "0.013"},
		"medium": {"1024x1024": "0.034", "1024x1536": "0.05", "1536x1024": "0.05"},
		"high":   {"1024x1024": "0.133", "1024x1536": "0.2", "1536x1024": "0.2"},
	},
	"gpt-image-1": {
		"low":    {"1024x1024": "0.011", "1024x1536": "0.016", "1536x1024": "0.016"},
		"medium": {"1024x1024": "0.042", "1024x1536": "0.063", "1536x1024": "0.063"},
		"high":   {"1024x1024": "0.167", "1024x1536": "0.25", "1536x1024": "0.25"},
	},
	"gpt-image-1-mini": {
		"low":    {"1024x1024": "0.005", "1024x1536": "0.006", "1536x1024": "0.006"},
		"medium": {"1024x1024": "0.011", "1024x1536": "0.015", "1536x1024": "0.015"},
		"high":   {"1024x1024": "0.036", "1024x1536": "0.052", "1536x1024": "0.052"},
	},
}

// imageOutputPerMillion is USD per 1M image output tokens. OpenAI's image
// generation guide says GPT Image 2 shares the per-token price of GPT Image
// 2.5 ($30/M); the pricing page provides the standard rates. See the source
// URLs above and https://developers.openai.com/api/docs/pricing.
var imageOutputPerMillion = map[string]string{"gpt-image-2": "30", "gpt-image-1.5": "32", "gpt-image-1": "40", "gpt-image-1-mini": "8"}

// addGeneratedImages adds one component per image kind, and names what it
// cannot price. It never adds a silent zero.
func (c *calculated) addGeneratedImages(request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot) {
	g := request.GeneratedImages
	if g == nil {
		return
	}
	keys := make([]string, 0, len(g.Images))
	for key := range g.Images {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		count := g.Images[key]
		parts := strings.Split(key, ":")
		component := seam.PricingComponent{Category: "image_generation_output", Units: intPtr(count), Unit: "image", Coverage: "unpriced",
			RateSource: imagePriceSource, RateSourceURL: imagePriceSourceURL}
		price := ""
		if len(parts) == 3 {
			price = publishedImagePrices[parts[0]][parts[1]][parts[2]]
		}
		if price == "" || count <= 0 {
			component.Reason = "image_price_unpublished:" + key
			c.missing = append(c.missing, "image_generation_output_unpriced")
			c.components = append(c.components, component)
			continue
		}
		component.UnitPrice = stringPtr(price)
		component.Reason = "published_per_image_price " + strings.Join(parts, " ")
		c.value(component, price, count*1000000)
	}
	partials := make([]string, 0, len(g.PartialImages))
	for generator := range g.PartialImages {
		partials = append(partials, generator)
	}
	sort.Strings(partials)
	for _, generator := range partials {
		count := g.PartialImages[generator]
		tokens := count * partialImageTokens
		component := seam.PricingComponent{Category: "image_generation_partial_images", ObservedTokens: intPtr(tokens), Units: intPtr(count),
			Unit: "partial image", Coverage: "unpriced", RateSource: imagePriceSource, RateSourceURL: imagePriceSourceURL}
		rate := imageOutputPerMillion[generator]
		if rate == "" {
			component.Reason = "image_output_rate_unpublished:" + generator
			c.missing = append(c.missing, "image_generation_partial_images_unpriced")
			c.components = append(c.components, component)
			continue
		}
		component.PricePerMillion = stringPtr(rate)
		c.value(component, rate, tokens)
	}
	if len(keys) > 0 {
		c.components = append(c.components, seam.PricingComponent{Category: "image_generation_prompt", Coverage: "unpriced",
			Reason: "image_model_prompt_tokens_not_reported_by_openai", RateSource: imagePriceSource, RateSourceURL: imagePriceSourceURL})
		c.missing = append(c.missing, "image_generation_prompt_tokens_unreported")
	}
	if g.ImageOutputTokens != nil && *g.ImageOutputTokens > 0 {
		// An image-output model's image tokens (Gemini IMAGE modality), taken
		// out of the text-rate output by textOutput: priced at the snapshot's
		// published image-output rate (pricing page "(images)" clause), or a
		// named unpriced component when the snapshot has none.
		c.add(request, snapshot, "image_output", g.ImageOutputTokens)
	}
}

// textOutput is the output quantity priced at the model's text rate. A
// reported image-modality count is taken out of it, so an image is never
// valued at the text rate; a count larger than the output is a named problem.
func (c *calculated) textOutput(request seam.PricingEstimateRequest, output *int64) *int64 {
	g := request.GeneratedImages
	if g == nil || g.ImageOutputTokens == nil || *g.ImageOutputTokens <= 0 || output == nil || *output < 0 {
		return output
	}
	if *g.ImageOutputTokens > *output {
		c.missing = append(c.missing, "image_output_tokens_exceed_output")
		return nil
	}
	text := *output - *g.ImageOutputTokens
	return &text
}

// value prices one component as rate x quantity/1M and adds it to the
// subtotal under the same currency rules as token components.
func (c *calculated) value(component seam.PricingComponent, rate string, quantity int64) {
	amount, err := moneyAmount(rate, quantity)
	if err != nil {
		component.Reason += ";published_rate_unparseable"
		c.missing = append(c.missing, component.Category+"_published_rate_unparseable")
		c.components = append(c.components, component)
		return
	}
	component.Amount, component.Currency, component.Coverage = &amount, "USD", "complete"
	c.components = append(c.components, component)
	c.hasValued = true
	if c.currency == nil {
		c.currency = stringPtr("USD")
	} else if *c.currency != "USD" {
		c.missing = append(c.missing, "mixed_currency")
		return
	}
	if c.subtotal == nil {
		c.subtotal = stringPtr(amount)
		return
	}
	if sum, ok := addMoney(*c.subtotal, amount); ok {
		c.subtotal = &sum
	} else {
		c.missing = append(c.missing, "amount_overflow_or_invalid")
	}
}
