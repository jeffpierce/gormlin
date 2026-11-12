package contextbudget

import "github.com/jeffpierce/gormlin/internal/seam"

// Jeff's ruling (2026-10-21 14:25), extended to every vendor: on a route that
// bills per token, a model whose pricing bills the WHOLE request at a higher
// rate once input passes a published price line (OpenAI: 272K; Anthropic
// Haiku 5.5: 100K) compacts under that line by default. A full-window choice,
// the conversation's own or else the account's, restores the model's full
// limit, and the measurement then says the higher rate applies past the line.
// Only model-fact windows are capped: a configured or default window is the
// operator's or Gormlin's own number, and the general context-window setting
// keeps its meaning through LimitWindow. The line itself is published pricing
// (price_line_source.go), never a local table.

// priceTier is the price line for the exact model on the route, or zero.
func priceTier(in WindowInput) (int64, string) {
	line := lookupPriceLine(in.RouteTypeID, in.VendorModelID)
	return line.Tokens, line.SourceURL
}

// capForPriceTier is the one decision both resolution and re-projection use.
// A limit at or under the tier never reaches long-context pricing.
func capForPriceTier(limit, tier int64, full bool) (tokens int64, capped string, optIn bool) {
	switch {
	case tier <= 0 || limit <= tier:
		return limit, "", false
	case full:
		return limit, "", true
	default:
		return tier, seam.ContextWindowCappedLongContextPricing, false
	}
}

// withPriceTier applies the tier to a provider-reported or documented window.
func (w Window) withPriceTier(in WindowInput) Window {
	tier, docURL := priceTier(in)
	if tier <= 0 || w.Tokens <= tier {
		return w
	}
	w.ModelLimit, w.PriceTier, w.PriceTierDocURL = w.Tokens, tier, docURL
	w.Tokens, w.Capped, w.OptIn = capForPriceTier(w.ModelLimit, tier, in.FullInputWindow)
	return w
}

// ReapplyPriceTier re-decides a measured window's cap under the opt-in in
// force (current configuration or the accepted operation), the way a
// configured window follows the settings in force. It never changes the
// model limit or the tier the measurement recorded.
func ReapplyPriceTier(m *seam.ContextWindowMeasurement, full bool) {
	if m == nil || m.WindowModelLimitTokens == nil || m.WindowPriceTierTokens == nil {
		return
	}
	tokens, capped, optIn := capForPriceTier(*m.WindowModelLimitTokens, *m.WindowPriceTierTokens, full)
	m.WindowTokens, m.WindowCapped, m.WindowLongContextOptIn = &tokens, capped, optIn
}
