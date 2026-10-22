package pricing

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/net/html"
)

var openAIModelToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
var openAIContextLimit = regexp.MustCompile(`(?i)<\s*([0-9]+)\s*([km])\s*context`)

func parseOpenAIPage(doc *html.Node, supplement *pageSupplement) (parsedPage, error) {
	page := parsedPage{currency: "USD"}
	tables := documentTables(doc)
	recognized := 0
	for _, table := range tables {
		rows := tableRows(table.node)
		if !openAIContextTable(rows) {
			continue
		}
		recognized++
		tier := openAITier(table.tier)
		for rowIndex, row := range rows[2:] {
			if len(row) != 9 {
				return parsedPage{}, fmt.Errorf("openai_table_row_shape_changed")
			}
			if strings.TrimSpace(row[0].text) == "" || strings.EqualFold(strings.TrimSpace(row[0].text), "All models") {
				continue
			}
			label := normalizeSpaces(row[0].text)
			modelID := strings.Fields(label)[0]
			if !openAIModelToken.MatchString(modelID) {
				return parsedPage{}, fmt.Errorf("openai_model_identity_shape_changed")
			}
			shortMax, longMin, hasBoundary := openAIContextBoundaries(doc)
			for bandIndex, band := range []string{"short_context", "long_context"} {
				start := 1 + bandIndex*4
				for i, category := range []string{"input", "cache_read", "cache_write", "output"} {
					cell := row[start+i]
					rate, err := publishedRate(cell.text)
					if err != nil {
						return parsedPage{}, fmt.Errorf("openai_price_cell_unrecognized")
					}
					item := seam.PricingRate{VendorID: "openai", ModelDisplayName: label, ServiceTier: tier, ContextBand: band, Category: category, Currency: "USD", PricePerMillion: rate.price, Available: rate.available, SourceLocator: fmt.Sprintf("table:%d/row:%d/column:%s", table.index, rowIndex+3, category)}
					if hasBoundary {
						if bandIndex == 0 {
							item.ContextMaxExclusive = shortMax
						} else {
							item.ContextMinInclusive = longMin
						}
					}
					page.rates = append(page.rates, parsedRate{rate: item, identityKey: modelID})
				}
			}
		}
	}
	islands, err := appendOpenAIIslandRows(doc, &page)
	if err != nil {
		return parsedPage{}, err
	}
	// The published page ships text-token rates either as static HTML tables or
	// as TextTokenPricingTables islands; either one is a recognized anchor.
	recognized += islands
	if err := appendOpenAIContextIslandRows(doc, &page); err != nil {
		return parsedPage{}, err
	}
	if recognized == 0 || len(page.rates) == 0 {
		return parsedPage{}, fmt.Errorf("openai_pricing_tables_not_found")
	}
	page.bands = bandOpenAIRates(doc, &page, supplement)
	return page, nil
}

func openAIContextTable(rows [][]htmlCell) bool {
	if len(rows) < 3 || len(rows[0]) < 9 || len(rows[1]) < 9 {
		return false
	}
	return strings.Contains(strings.ToLower(rows[0][1].text), "short context") && strings.Contains(strings.ToLower(rows[0][5].text), "long context") && strings.EqualFold(rows[1][0].text, "Model")
}

func openAITier(value string) string {
	if tier, ok := seam.PricingServiceTierID("openai", value); ok {
		return tier
	}
	return ""
}

func parseOpenAIContextLimit(label string) (int64, bool) {
	m := openAIContextLimit.FindStringSubmatch(label)
	return 0, len(m) == 3
}
