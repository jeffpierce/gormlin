package pricing

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenAI bills its 2.6 image models by the token and publishes no per-image
// price. The pricing page's Markdown lists the rates under the Standard speed:
//
//	| Model | Modality | Input | Output | Cached input |
//	| gpt-image-2.6-sunburst | Image | $8.00 | $30.00 | $2.00 |
//	| gpt-image-2.6-sunburst | Text | $5.00 | - | $1.25 |
//
// They enter the snapshot under the image model's own ID with the categories
// below, so a chat model's rate lookup (which matches its own model ID) never
// meets them, and a change to this table cannot fail the rest of the page.

// imageToolCategory names the snapshot category for one modality and column.
var imageToolCategory = map[string][3]string{
	"image": {"image_tool_image_input", "image_tool_image_output", "image_tool_cached_image_input"},
	"text":  {"image_tool_text_input", "image_tool_text_output", "image_tool_cached_text_input"},
}

// imageToolTokenCategory maps a reported token kind (seam.PricingGeneratedImages
// ToolTokens) to its snapshot category.
var imageToolTokenCategory = map[string]string{
	"text_input": "image_tool_text_input", "image_input": "image_tool_image_input",
	"cached_text_input": "image_tool_cached_text_input", "cached_image_input": "image_tool_cached_image_input",
	"image_output": "image_tool_image_output",
}

// openAIImageToolRates reads the Standard image-token table. It returns the
// rates and, when none were read, the cause.
func openAIImageToolRates(supplement *pageSupplement) ([]seam.PricingRate, string) {
	if supplement == nil || len(supplement.body) == 0 {
		return nil, "markdown_pricing_page_unavailable"
	}
	lines := strings.Split(strings.ReplaceAll(string(supplement.body), "\r\n", "\n"), "\n")
	for i, line := range lines {
		if strings.Join(markdownCells(line), "|") != "Model|Modality|Input|Output|Cached input" || !strings.HasPrefix(strings.TrimSpace(line), "|") {
			continue
		}
		if speedLabel(lines, i) != "Standard" {
			continue
		}
		var rates []seam.PricingRate
		for row := i + 2; row < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[row]), "|"); row++ {
			cells := markdownCells(lines[row])
			categories, known := imageToolCategory[strings.ToLower(cells[1%len(cells)])]
			if len(cells) != 5 || !known || !openAIModelToken.MatchString(cells[0]) {
				return nil, fmt.Sprintf("image_token_table_row_unrecognized_line_%d", row+1)
			}
			for column, category := range categories {
				price, err := publishedRate(cells[2+column])
				if err != nil {
					return nil, fmt.Sprintf("image_token_table_price_unrecognized_line_%d", row+1)
				}
				rates = append(rates, seam.PricingRate{VendorID: "openai", VendorModelID: cells[0], ModelDisplayName: cells[0],
					ServiceTier: "standard", Category: category, Currency: "USD", PricePerMillion: price.price, Available: price.available,
					SourceLocator: fmt.Sprintf("markdown:image_tokens:line_%d", row+1), RateSource: rateSourceMarkdown, RateSourceURL: supplement.url})
			}
		}
		if len(rates) == 0 {
			return nil, "image_token_table_empty"
		}
		return rates, ""
	}
	return nil, "image_token_table_not_found"
}

// speedLabel is the nearest line of text above a table that is not blank and
// not a heading: the page prints the speed ("Standard", "Batch") there.
func speedLabel(lines []string, table int) string {
	for i := table - 1; i >= 0 && i >= table-12; i-- {
		text := strings.TrimSpace(lines[i])
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		return text
	}
	return ""
}

// imageToolRate finds the published Standard rate for one image model and category.
func imageToolRate(snapshot *seam.PricingSnapshot, generator, category string) *seam.PricingRate {
	if snapshot == nil {
		return nil
	}
	for i := range snapshot.Rates {
		rate := &snapshot.Rates[i]
		if rate.VendorID == "openai" && rate.VendorModelID == generator && rate.Category == category &&
			rate.ServiceTier == "standard" && rate.Available && rate.PricePerMillion != nil {
			return rate
		}
	}
	return nil
}
