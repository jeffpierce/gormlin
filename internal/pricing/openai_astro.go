package pricing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/net/html"
)

func appendOpenAIIslandRows(doc *html.Node, page *parsedPage) (int, error) {
	islands := 0
	shortMax, _, hasContextBoundary := openAIContextBoundaries(doc)
	existing := map[string]bool{}
	for _, r := range page.rates {
		existing[r.identityKey+"|"+r.rate.ServiceTier+"|"+r.rate.Category] = true
	}
	var walk func(*html.Node) error
	walk = func(n *html.Node) error {
		if n.Type == html.ElementNode && n.Data == "astro-island" && attribute(n, "component-export") == "TextTokenPricingTables" {
			islands++
			var props map[string]any
			decoder := json.NewDecoder(bytes.NewBufferString(attribute(n, "props")))
			decoder.UseNumber()
			if err := decoder.Decode(&props); err != nil {
				return fmt.Errorf("openai_island_props_unrecognized")
			}
			tier := astroString(props["tier"])
			rows, ok := astroArray(props["rows"])
			if !ok {
				return fmt.Errorf("openai_island_rows_unrecognized")
			}
			for i, entry := range rows {
				cells, ok := astroArray(entry)
				if !ok || len(cells) < 4 || len(cells) > 5 {
					return fmt.Errorf("openai_island_row_shape_changed")
				}
				label := strings.TrimSpace(astroRowLabel(cells[0]))
				if label == "" {
					return fmt.Errorf("openai_island_model_missing")
				}
				fields := strings.Fields(label)
				model := fields[0]
				_, hasContextCap := parseOpenAIContextLimit(label)
				values := map[string]any{"input": cells[1], "cache_read": cells[2], "output": cells[len(cells)-1]}
				if len(cells) == 5 {
					values["cache_write"] = cells[3]
				} else {
					values["cache_write"] = nil
				}
				for _, category := range []string{"input", "cache_read", "cache_write", "output"} {
					key := model + "|" + tier + "|" + category
					if existing[key] {
						continue
					}
					price, available, err := astroPrice(astroUnwrap(values[category]))
					if err != nil {
						return fmt.Errorf("openai_island_price_shape_changed")
					}
					rate := seam.PricingRate{VendorID: "openai", VendorModelID: model, ModelDisplayName: label, ServiceTier: tier, Category: category, Currency: "USD", PricePerMillion: price, Available: available, SourceLocator: fmt.Sprintf("TextTokenPricingTables/tier:%s/row:%d/column:%s", tier, i, category)}
					if hasContextCap {
						rate.ContextBand = "short_context"
						if hasContextBoundary {
							rate.ContextMaxExclusive = shortMax
						}
					}
					page.rates = append(page.rates, parsedRate{rate: rate, identityKey: model})
					existing[key] = true
				}
			}
			if err := appendOpenAILongContextRows(props, tier, page); err != nil {
				return err
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			if err := walk(child); err != nil {
				return err
			}
		}
		return nil
	}
	err := walk(doc)
	return islands, err
}

func astroArray(value any) ([]any, bool) {
	items, ok := value.([]any)
	if !ok || len(items) != 2 {
		return nil, false
	}
	tag, ok := items[0].(json.Number)
	if !ok || tag.String() != "0" && tag.String() != "1" {
		return nil, false
	}
	result, ok := items[1].([]any)
	return result, ok
}

func astroString(value any) string {
	if value == nil {
		return ""
	}
	if pair, ok := value.([]any); ok && len(pair) == 2 {
		return astroString(pair[1])
	}
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}

// astroRowLabel reads a row's model cell. The page ships it as a string, or
// for a deprecated model as {"label":[0,"gpt-5.4-nano"],"deprecated":[0,true]}.
func astroRowLabel(value any) string {
	if fields, ok := astroUnwrap(value).(map[string]any); ok {
		return astroString(fields["label"])
	}
	return astroString(value)
}

func astroUnwrap(value any) any {
	if pair, ok := value.([]any); ok && len(pair) == 2 {
		return pair[1]
	}
	return value
}

func astroPrice(value any) (*string, bool, error) {
	if value == nil {
		return nil, false, nil
	}
	if text, ok := value.(string); ok {
		return astroPrice(&text)
	}
	if text, ok := value.(*string); ok {
		p, err := publishedRate("$" + *text)
		if strings.TrimSpace(*text) == "-" {
			return nil, false, nil
		}
		return p.price, p.available, err
	}
	number, ok := value.(json.Number)
	if !ok {
		return nil, false, fmt.Errorf("numeric_price_expected")
	}
	raw := number.String()
	if strings.HasPrefix(raw, "-") {
		return nil, false, fmt.Errorf("negative_price")
	}
	if strings.ContainsAny(raw, "eE") {
		return nil, false, fmt.Errorf("scientific_price_not_supported")
	}
	if strings.Contains(raw, ".") {
		raw = strings.TrimRight(strings.TrimRight(raw, "0"), ".")
	}
	if raw == "" {
		raw = "0"
	}
	return &raw, true, nil
}
