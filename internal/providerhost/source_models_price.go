package providerhost

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ModelRateQuoter prices a request that has not happened against the pricing
// catalog (pricing.Store.Quote), the authority Auto's route costs also read.
type ModelRateQuoter interface {
	Quote(context.Context, seam.PricingEstimateRequest) (seam.PricingEstimate, error)
}

// WithModelRates lets the Chat model menu show the catalog's published rate for
// a first-party model whose own listing states none (Anthropic, OpenAI, Gemini).
// The rate is read through the same Quote as route costs: nothing is copied.
func WithModelRates(quoter ModelRateQuoter) SourceModelsOption {
	return func(c *SourceModelsCommand) {
		if c != nil && quoter != nil {
			c.rates = quoter
		}
	}
}

// catalogRateSample is a small token count so the quote lands in the short-
// context band; the per-million rate is read from the priced components.
const catalogRateSample = int64(1000)

// withCatalogRates returns models with ListedPrice filled from the catalog where
// the listing stated none. A model the catalog cannot price is left without a
// price and the cause is logged; the picker then says unpriced.
func (c *SourceModelsCommand) withCatalogRates(ctx context.Context, route SourceModelsAccountRoute, models []seam.ProviderModel) []seam.ProviderModel {
	vendor, ok := seam.PricingSourceVendorID(route.VendorID)
	if c.rates == nil || !ok || (vendor != seam.PricingSourceAnthropic && vendor != seam.PricingSourceOpenAI && vendor != seam.PricingSourceGemini) {
		return models
	}
	out := make([]seam.ProviderModel, len(models))
	copy(out, models)
	priced, missing := 0, 0
	for i := range out {
		if out[i].ListedPrice != nil {
			continue
		}
		in, outRate, cause := c.catalogRate(ctx, route, vendor, out[i].ID)
		if cause != "" {
			missing++
			c.log.Debug("source models catalog rate unavailable", "module", "providerhost", "account_id", route.AccountID,
				"route_instance_id", route.RouteInstanceID, "model", out[i].ID, "cause", cause)
			continue
		}
		out[i].ListedPrice = &seam.ModelListedPrice{InputPerMillion: in, OutputPerMillion: outRate}
		priced++
	}
	c.log.Log(ctx, slog.LevelDebug, "source models catalog rates", "module", "providerhost", "account_id", route.AccountID,
		"route_instance_id", route.RouteInstanceID, "vendor", vendor, "priced", priced, "unpriced", missing)
	return out
}

func (c *SourceModelsCommand) catalogRate(ctx context.Context, route SourceModelsAccountRoute, vendor, model string) (string, string, string) {
	zero, n := int64(0), catalogRateSample
	quote, err := c.rates.Quote(ctx, seam.PricingEstimateRequest{AttemptID: "model-menu-rate", AccountID: seam.OpaqueID(route.AccountID),
		RouteInstanceID: seam.OpaqueID(route.RouteInstanceID), RouteTypeID: seam.OpaqueID(route.RouteTypeID), RouteGeneration: route.RouteGeneration,
		VendorID: vendor, VendorModelID: model, Kind: seam.PricingEstimatedAPI, ServiceTier: "standard", ServiceTierBasis: "model_menu_list_rate",
		Counters: seam.UsageCounters{InputTokens: &n, OutputTokens: &n, CacheReadTokens: &zero, CacheWriteTokens: &zero,
			CacheWrite5mTokens: &zero, CacheWrite1hTokens: &zero}, CacheWrite5mTokens: &zero, CacheWrite1hTokens: &zero, UsageCoverage: "complete"})
	if err != nil {
		return "", "", "pricing_quote_failed"
	}
	in, out := "", ""
	for _, comp := range quote.Components {
		if comp.PricePerMillion == nil || *comp.PricePerMillion == "" {
			continue
		}
		switch comp.Category {
		case "input":
			in = *comp.PricePerMillion
		case "output":
			out = *comp.PricePerMillion
		}
	}
	if in == "" || out == "" {
		cause := "pricing_rate_missing"
		if len(quote.MissingCategories) > 0 {
			cause += ":" + quote.MissingCategories[0]
		}
		return "", "", cause
	}
	return in, out, ""
}
