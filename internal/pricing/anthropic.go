package pricing

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/net/html"
)

var anthropicContext = regexp.MustCompile(`(?i)prompts?\s+(up to|over)\s+([0-9][0-9,]*)\s+tokens`)

func parseAnthropicPage(doc *html.Node) (parsedPage, error) {
	page := parsedPage{currency: "USD"}
	recognized := 0
	for _, table := range documentTables(doc) {
		tier, ok := anthropicTier(table.heading)
		if !ok {
			continue
		}
		rows := tableRows(table.node)
		header := anthropicHeader(rows)
		if header < 0 {
			continue
		}
		recognized++
		for rowIndex, row := range rows[header+1:] {
			if len(row) < 3 || row[0].text == "" || strings.EqualFold(row[0].text, "Name") || row[0].attrs["colspan"] != "" {
				continue
			}
			model, docURL := row[0].text, row[0].href
			model = normalizeSpaces(model)
			if model == "" {
				return parsedPage{}, fmt.Errorf("anthropic_model_row_unrecognized")
			}
			min, max, band, err := rowContextBounds(row)
			if err != nil {
				return parsedPage{}, err
			}
			for col, category := range headerCategories(rows[header]) {
				if col >= len(row) || category == "" {
					continue
				}
				price, err := publishedRate(row[col].text)
				if err != nil {
					return parsedPage{}, fmt.Errorf("anthropic_price_cell_unrecognized_table_%d_row_%d_column_%d", table.index, rowIndex, col)
				}
				rate := seam.PricingRate{VendorID: "anthropic", ModelDisplayName: model,
					ServiceTier: tier, ContextBand: band, ContextMinInclusive: min,
					ContextMaxExclusive: max, Category: category, Currency: "USD",
					PricePerMillion: price.price, Available: price.available,
					SourceLocator: fmt.Sprintf("table:%d/row:%d/column:%s", table.index, rowIndex+header+2, category)}
				page.rates = append(page.rates, parsedRate{rate: rate, identityKey: model, documentURL: docURL})
			}
		}
	}
	if recognized == 0 || len(page.rates) == 0 {
		return parsedPage{}, fmt.Errorf("anthropic_pricing_tables_not_found")
	}
	return page, nil
}

func rowContextBounds(row []htmlCell) (*int64, *int64, string, error) {
	var min, max *int64
	band := ""
	for _, cell := range row {
		cellMin, cellMax, cellBand, err := contextBounds(cell.text)
		if err != nil {
			return nil, nil, "", err
		}
		if cellBand == "" {
			continue
		}
		if band != "" && band != cellBand {
			return nil, nil, "", fmt.Errorf("anthropic_context_band_conflict")
		}
		band, min, max = cellBand, cellMin, cellMax
	}
	return min, max, band, nil
}

func anthropicTier(heading string) (string, bool) {
	value := strings.ToLower(normalizeSpaces(heading))
	fields := strings.Fields(value)
	if len(fields) > 3 {
		fields = fields[:3]
	}
	value = strings.Join(fields, " ")
	switch {
	case strings.HasPrefix(value, "model pricing"):
		return seam.PricingServiceTierID("anthropic", "standard")
	case strings.HasPrefix(value, "fast mode pricing"):
		return seam.PricingServiceTierID("anthropic", "fast")
	case strings.HasPrefix(value, "batch processing"):
		return seam.PricingServiceTierID("anthropic", "batch")
	}
	return "", false
}

func anthropicHeader(rows [][]htmlCell) int {
	for i, row := range rows {
		joined := strings.ToLower(strings.Join(cellTexts(row), " | "))
		if strings.Contains(joined, "input") && strings.Contains(joined, "output") {
			return i
		}
	}
	return -1
}

func headerCategories(row []htmlCell) map[int]string {
	result := map[int]string{}
	for i, cell := range row {
		header := strings.ToLower(normalizeSpaces(cell.text))
		switch {
		case header == "input":
			result[i] = "input"
		case header == "output":
			result[i] = "output"
		case strings.Contains(header, "5m write"):
			result[i] = "cache_write_5m"
		case strings.Contains(header, "1h write"):
			result[i] = "cache_write_1h"
		case strings.Contains(header, "hit"):
			result[i] = "cache_read"
		}
	}
	return result
}

func cellTexts(row []htmlCell) []string {
	result := make([]string, len(row))
	for i := range row {
		result[i] = row[i].text
	}
	return result
}

func contextBounds(text string) (*int64, *int64, string, error) {
	match := anthropicContext.FindStringSubmatch(text)
	if len(match) != 3 {
		return nil, nil, "", nil
	}
	value, err := parseInteger(strings.ReplaceAll(match[2], ",", ""))
	if err != nil || value == int64(^uint64(0)>>1) {
		return nil, nil, "", fmt.Errorf("anthropic_context_threshold_unrecognized")
	}
	if strings.EqualFold(match[1], "up to") {
		return nil, ptrInt64(value + 1), "up_to_" + match[2], nil
	}
	return ptrInt64(value + 1), nil, "over_" + match[2], nil
}

func parseInteger(value string) (int64, error) {
	var parsed int64
	_, err := fmt.Sscan(value, &parsed)
	return parsed, err
}

func ptrInt64(value int64) *int64 { return &value }
