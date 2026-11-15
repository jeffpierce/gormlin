package pricing

import (
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// openAILongRowKeys are a TextTokenPricingTables longContextRows entry's
// fields, in openAIBandCategories order.
var openAILongRowKeys = [4]string{"input", "cachedInput", "cacheWrite", "output"}

// appendOpenAILongContextRows reads the long-context prices an island ships
// in its own props (today only the "cyber" model-group table does):
//
//	"longContextRows":[0,{"gpt-5.6-sol":[0,{"input":[0,8],"cachedInput":[0,0.8],"cacheWrite":[0,10],"output":[0,30]}]}]
func appendOpenAILongContextRows(props map[string]any, tier string, page *parsedPage) error {
	raw, present := props["longContextRows"]
	if !present || tier == "" {
		return nil
	}
	models, ok := astroUnwrap(raw).(map[string]any)
	if !ok {
		return fmt.Errorf("openai_long_context_rows_unrecognized")
	}
	names := make([]string, 0, len(models))
	for name := range models {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, model := range names {
		if !openAIModelToken.MatchString(model) {
			return fmt.Errorf("openai_long_context_model_unrecognized")
		}
		cells, ok := astroUnwrap(models[model]).(map[string]any)
		if !ok {
			return fmt.Errorf("openai_long_context_row_shape_changed")
		}
		for c, key := range openAILongRowKeys {
			value, present := cells[key]
			if !present {
				return fmt.Errorf("openai_long_context_row_shape_changed")
			}
			price, available, err := astroPrice(astroUnwrap(value))
			if err != nil {
				return fmt.Errorf("openai_long_context_price_shape_changed")
			}
			category := openAIBandCategories[c]
			if _, exists := longRateIndex(page, model, tier, category); exists {
				continue
			}
			rate := seam.PricingRate{VendorID: "openai", VendorModelID: model, ModelDisplayName: model, ServiceTier: tier,
				ContextBand: bandLong, Category: category, Currency: "USD", PricePerMillion: price, Available: available,
				SourceLocator: fmt.Sprintf("TextTokenPricingTables/tier:%s/longContextRows/model:%s/column:%s", tier, model, category)}
			page.rates = append(page.rates, parsedRate{rate: rate, identityKey: model})
		}
	}
	return nil
}

// joinOpenAIMarkdown attaches the markdown's long-context prices to the
// page's own short rows. A markdown row is used only when its short prices
// equal the page's short prices for the same model and tier, so both
// documents describe the same price list.
func joinOpenAIMarkdown(page *parsedPage, md *openAIMarkdown, supplement *pageSupplement, report *openAIBandReport) {
	report.MarkdownRows = len(md.rows)
	conflicted := map[string]bool{}
	for _, row := range md.rows {
		key := row.model + "/" + row.tier
		if conflicted[key] {
			continue
		}
		shorts := shortRateIndexes(page, row.model, row.tier)
		if len(shorts) == 0 {
			report.UnmatchedRows = appendUnique(report.UnmatchedRows, key)
			continue
		}
		if !shortPricesAgree(page, shorts, row.short) {
			report.Conflicts = appendUnique(report.Conflicts, key+":short_prices_disagree")
			invalidateOpenAIModelTier(page, row.model, row.tier)
			conflicted[key] = true
			continue
		}
		display := ""
		for _, idx := range shorts {
			page.rates[idx].rate.ContextBand = bandShort
			display = page.rates[idx].rate.ModelDisplayName
		}
		for c, category := range openAIBandCategories {
			price := row.long[c]
			if idx, exists := longRateIndex(page, row.model, row.tier, category); exists {
				existing := &page.rates[idx].rate
				if existing.Available != price.available || !equalPrice(existing.PricePerMillion, price.price) {
					existing.ContextBand = bandUnresolved
					existing.SourceLocator += ";long_context_sources_disagree"
					report.Conflicts = appendUnique(report.Conflicts, key+":long_"+category+"_disagrees")
					conflicted[key] = true
				}
				continue
			}
			rate := seam.PricingRate{VendorID: "openai", VendorModelID: row.model, ModelDisplayName: display, ServiceTier: row.tier,
				ContextBand: bandLong, Category: category, Currency: "USD", PricePerMillion: price.price, Available: price.available,
				RateSource: rateSourceMarkdown, RateSourceURL: supplement.url,
				SourceLocator: fmt.Sprintf("markdown/line:%d/column:long_context_%s;sha256=%s", row.line, category, supplement.sha256)}
			page.rates = append(page.rates, parsedRate{rate: rate, identityKey: row.model})
			report.MarkdownLongRates++
		}
		if conflicted[key] {
			invalidateOpenAIModelTier(page, row.model, row.tier)
		}
	}
}

// shortRateIndexes maps category to the page's single-band or short-band row.
func shortRateIndexes(page *parsedPage, model, tier string) map[string]int {
	out := map[string]int{}
	for i, item := range page.rates {
		r := item.rate
		if item.identityKey != model || r.ServiceTier != tier || r.VendorID != "openai" || (r.ContextBand != "" && r.ContextBand != bandShort) {
			continue
		}
		if _, seen := out[r.Category]; !seen {
			out[r.Category] = i
		}
	}
	return out
}

func shortPricesAgree(page *parsedPage, shorts map[string]int, published [4]parsedPrice) bool {
	for c, category := range openAIBandCategories {
		idx, ok := shorts[category]
		if !ok {
			if published[c].available {
				return false
			}
			continue
		}
		r := page.rates[idx].rate
		if r.Available != published[c].available || !equalPrice(r.PricePerMillion, published[c].price) {
			return false
		}
	}
	return true
}

func longRateIndex(page *parsedPage, model, tier, category string) (int, bool) {
	for i, item := range page.rates {
		r := item.rate
		if item.identityKey == model && r.ServiceTier == tier && r.Category == category && r.ContextBand == bandLong {
			return i, true
		}
	}
	return 0, false
}

func appendUnique(list []string, value string) []string {
	for _, v := range list {
		if v == value {
			return list
		}
	}
	return append(list, value)
}

// Conflicting evidence cannot be restored by later threshold fallback or a
// duplicate source row. Retain prices as diagnostic evidence, never valuation.
func invalidateOpenAIModelTier(page *parsedPage, model, tier string) {
	for i := range page.rates {
		r := &page.rates[i]
		if r.rate.VendorID == "openai" && r.identityKey == model && r.rate.ServiceTier == tier {
			r.rate.ContextBand = bandUnresolved
			r.rate.ContextMinInclusive, r.rate.ContextMaxExclusive = nil, nil
			r.rate.SourceLocator += ";published_price_sources_disagree"
		}
	}
}
