package usagevaluation

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PricingQuoter prices a request without keeping it (pricing.Store.Quote).
type PricingQuoter interface {
	Quote(context.Context, seam.PricingEstimateRequest) (seam.PricingEstimate, error)
}

// Quote prices a request that has not happened, described as an attempt
// view (its attribution and counters), by the same request rules as
// ValueAttempts and the same pricing arithmetic, keeping nothing. reason is
// the typed cause when it cannot be priced: the request rules refused it, or
// a rate is missing ("pricing_rate_missing:<categories>"). A price is never
// guessed: a quote with no reason and no amount is a model whose host states
// prices that cannot be worked out for a request (seam.PriceStatedNotApplied).
func (e *Evaluator) Quote(ctx context.Context, view seam.UsageAttemptView) (seam.PricingEstimate, string) {
	request, state, reason := e.requestFor(view)
	if state != "estimable" {
		return seam.PricingEstimate{}, reason
	}
	quoter, ok := e.pricing.(PricingQuoter)
	if !ok {
		return seam.PricingEstimate{}, "pricing_quote_unavailable"
	}
	quote, err := quoter.Quote(ctx, request)
	if err != nil {
		return seam.PricingEstimate{}, "pricing_quote_failed"
	}
	if quote.Amount == nil && !seam.PriceStatedNotApplied(quote.MissingCategories) {
		missing := quote.MissingCategories
		if len(missing) == 0 {
			missing = []string{quote.Coverage}
		}
		return quote, "pricing_rate_missing:" + strings.Join(missing, ",")
	}
	return quote, ""
}
