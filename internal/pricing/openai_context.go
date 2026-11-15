package pricing

import (
	"bytes"
	"encoding/json"
	"fmt"
	stdhtml "html"
	"regexp"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/net/html"
)

var openAIShortBandTooltip = regexp.MustCompile(`≤\s*([0-9,]+)\s*([KM]?)\s+input tokens`)
var openAILongBandTooltip = regexp.MustCompile(`>\s*([0-9,]+)\s*([KM]?)\s+input tokens`)

func openAIContextBoundaries(doc *html.Node) (*int64, *int64, bool) {
	short, long, ok, _ := openAIContextBoundaryEvidence(doc)
	return short, long, ok
}

func openAIContextBoundaryEvidence(doc *html.Node) (*int64, *int64, bool, bool) {
	var short, long *int64
	seen, conflict := false, false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "astro-island" && attribute(n, "component-export") == "GroupedPricingTable" {
			props := stdhtml.UnescapeString(attribute(n, "props"))
			sm, lm := openAIShortBandTooltip.FindStringSubmatch(props), openAILongBandTooltip.FindStringSubmatch(props)
			if len(sm) == 3 || len(lm) == 3 {
				if len(sm) != 3 || len(lm) != 3 {
					conflict = true
				} else {
					currentShort, currentLong := openAIBoundaryValue(sm[1], sm[2]), openAIBoundaryValue(lm[1], lm[2])
					if currentShort == nil || currentLong == nil || *currentShort != *currentLong {
						conflict = true
					} else if seen && *short != *currentShort {
						conflict = true
					} else {
						short, long, seen = currentShort, currentLong, true
					}
				}
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(doc)
	if conflict || !seen || short == nil || long == nil || *short != *long {
		return nil, nil, false, conflict
	}
	if *short == int64(^uint64(0)>>1) {
		return nil, nil, false, true
	}
	boundary := *short + 1
	return &boundary, &boundary, true, false
}

func appendOpenAIContextIslandRows(doc *html.Node, page *parsedPage) error {
	shortMax, longMin, ok := openAIContextBoundaries(doc)
	if !ok {
		return nil
	}
	replaced := map[string]bool{}
	contextModels := map[string]bool{}
	foundContextIsland := false
	var walk func(*html.Node) error
	walk = func(n *html.Node) error {
		if n.Type == html.ElementNode && n.Data == "astro-island" && attribute(n, "component-export") == "GroupedPricingTable" {
			props, err := decodeIslandProps(attribute(n, "props"))
			if err != nil {
				return fmt.Errorf("openai_context_props_unrecognized")
			}
			headings, ok := astroArray(props["headings"])
			if !ok || !openAIContextHeadings(headings) {
				return walkChildren(n, walk)
			}
			foundContextIsland = true
			tier := openAIIslandTier(n)
			groups, ok := astroArray(props["groups"])
			if !ok {
				return fmt.Errorf("openai_context_groups_unrecognized")
			}
			for groupIndex, entry := range groups {
				group, ok := astroUnwrap(entry).(map[string]any)
				if !ok {
					return fmt.Errorf("openai_context_group_shape_changed")
				}
				model := astroString(group["model"])
				if !openAIModelToken.MatchString(model) {
					return fmt.Errorf("openai_context_model_unrecognized")
				}
				rows, ok := astroArray(group["rows"])
				if !ok {
					return fmt.Errorf("openai_context_rows_unrecognized")
				}
				for rowIndex, rowEntry := range rows {
					cells, ok := astroArray(rowEntry)
					if !ok || len(cells) != 8 {
						return fmt.Errorf("openai_context_row_shape_changed")
					}
					prices := make([]parsedPrice, len(cells))
					for column, cell := range cells {
						price, available, err := astroPrice(astroUnwrap(cell))
						if err != nil {
							return fmt.Errorf("openai_context_price_shape_changed")
						}
						prices[column] = parsedPrice{price: price, available: available}
					}
					rowTier := tier
					joinedTier := false
					if rowTier == "" {
						rowTier = matchingOpenAITier(page, model, prices[:4])
						joinedTier = rowTier != ""
					}
					if rowIndex == 0 && !replaced[model+"|"+rowTier] {
						removeOpenAIRates(page, model, rowTier)
						contextModels[model] = true
						replaced[model+"|"+rowTier] = true
					}
					for column, category := range []string{"input", "cache_read", "cache_write", "output", "input", "cache_read", "cache_write", "output"} {
						min, max, band := (*int64)(nil), (*int64)(nil), "short_context"
						if column >= 4 {
							min, band = longMin, "long_context"
						} else {
							max = shortMax
						}
						locator := fmt.Sprintf("GroupedPricingTable/group:%d/row:%d/column:%d", groupIndex, rowIndex, column)
						if joinedTier {
							locator += ";tier_join=exact_short_category_currency_rates"
						} else if tier == "" {
							locator += ";tier_unresolved=no_unique_exact_short_rate_match"
						}
						rate := seam.PricingRate{VendorID: "openai", VendorModelID: model, ModelDisplayName: model,
							ServiceTier: rowTier, ContextBand: band, ContextMinInclusive: min, ContextMaxExclusive: max,
							Category: category, Currency: "USD", PricePerMillion: prices[column].price, Available: prices[column].available,
							SourceLocator: locator}
						page.rates = append(page.rates, parsedRate{rate: rate, identityKey: model})
					}
				}
			}
		}
		return walkChildren(n, walk)
	}
	if err := walk(doc); err != nil {
		return err
	}
	for model := range contextModels {
		markUnjoinedContextRates(page, model)
	}
	if !foundContextIsland {
		return fmt.Errorf("openai_context_table_shape_changed")
	}
	return nil
}

type parsedPrice struct {
	price     *string
	available bool
}

func matchingOpenAITier(page *parsedPage, model string, short []parsedPrice) string {
	if len(short) != 4 {
		return ""
	}
	categories := []string{"input", "cache_read", "cache_write", "output"}
	candidates := map[string]bool{}
	for _, row := range page.rates {
		if row.identityKey == model && row.rate.ServiceTier != "" && row.rate.ContextBand == "" {
			candidates[row.rate.ServiceTier] = true
		}
	}
	matches := []string{}
	for tier := range candidates {
		all := true
		for i, category := range categories {
			found := false
			for _, row := range page.rates {
				if row.identityKey != model || row.rate.ServiceTier != tier || row.rate.ContextBand != "" || row.rate.Category != category {
					continue
				}
				if row.rate.Currency == "USD" && row.rate.Available == short[i].available && equalPrice(row.rate.PricePerMillion, short[i].price) {
					found = true
					break
				}
			}
			if !found {
				all = false
				break
			}
		}
		if all {
			matches = append(matches, tier)
		}
	}
	if len(matches) != 1 {
		return ""
	}
	return matches[0]
}

func equalPrice(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func openAIContextHeadings(values []any) bool {
	if len(values) != 9 || astroString(values[0]) != "Model" {
		return false
	}
	return strings.Contains(strings.ToLower(astroString(values[1])), "short context") &&
		strings.Contains(strings.ToLower(astroString(values[5])), "long context")
}

func openAIIslandTier(n *html.Node) string {
	for parent := n.Parent; parent != nil; parent = parent.Parent {
		if hasAttribute(parent, "data-content-switcher-pane") {
			return openAITier(attribute(parent, "data-value"))
		}
		if hasAttribute(parent, "data-content-switcher-root") {
			return openAITier(attribute(parent, "data-content-switcher-initial"))
		}
	}
	return ""
}

func removeOpenAIRates(page *parsedPage, model, tier string) {
	kept := page.rates[:0]
	for _, item := range page.rates {
		if item.identityKey == model && item.rate.ServiceTier == tier && item.rate.VendorID == "openai" {
			continue
		}
		kept = append(kept, item)
	}
	page.rates = kept
}

func markUnjoinedContextRates(page *parsedPage, model string) {
	for i := range page.rates {
		item := &page.rates[i]
		if item.identityKey == model && item.rate.VendorID == "openai" && item.rate.ContextBand == "" {
			item.rate.ContextBand = "context_split_unresolved"
			item.rate.ContextMinInclusive = nil
			item.rate.ContextMaxExclusive = nil
			item.rate.SourceLocator += ";context_split_tier_unresolved"
		}
	}
}

func walkChildren(n *html.Node, walk func(*html.Node) error) error {
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if err := walk(child); err != nil {
			return err
		}
	}
	return nil
}

func decodeIslandProps(raw string) (map[string]any, error) {
	var props map[string]any
	decoder := json.NewDecoder(bytes.NewBufferString(stdhtml.UnescapeString(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&props); err != nil {
		return nil, err
	}
	return props, nil
}

func openAIBoundaryValue(number, unit string) *int64 {
	n, err := strconv.ParseInt(strings.ReplaceAll(number, ",", ""), 10, 64)
	if err != nil || n <= 0 {
		return nil
	}
	factor := int64(1)
	switch strings.ToUpper(unit) {
	case "K":
		factor = 1000
	case "M":
		factor = 1000000
	}
	if n > int64(^uint64(0)>>1)/factor {
		return nil
	}
	value := n * factor
	return &value
}
