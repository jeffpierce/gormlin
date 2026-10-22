package contextbudget

import "github.com/jeffpierce/gormlin/internal/seam"

// Jeff's ruling (2026-10-21 14:25): on a vendor's own API route, a model
// whose pricing bills the WHOLE request at a long-context rate once input
// passes a documented tier (OpenAI: 272K input tokens) compacts under that
// tier by default. The account's explicit opt-in (FullInputWindow) restores
// the model's full limit, and the measurement then says long-context pricing
// applies past the tier. Only model-fact windows are capped: a configured or
// default window is the operator's or Gormlin's own number, and the general
// context-window setting keeps its meaning through LimitWindow.

// priceTier is the documented long-context price tier for the exact model on
// the vendor's own route, or zero when the docs state none.
func priceTier(in WindowInput) (int64, string) {
	table, ok := documentedTables[in.RouteTypeID]
	if !ok || in.VendorModelID == "" {
		return 0, ""
	}
	limit, found := table.lookup(in.VendorModelID)
	if !found || limit.PriceTierInputTokens <= 0 {
		return 0, ""
	}
	return limit.PriceTierInputTokens, limit.PriceTierDocURL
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
