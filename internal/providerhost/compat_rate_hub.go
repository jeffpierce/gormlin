package providerhost

import (
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CompatRateHub carries an account's stated rates from its model listing to
// the pricing authority. The host opens provider resources before pricing, so
// the publisher is attached later; until then rates are simply read again on
// the next listing.
type CompatRateHub struct {
	target atomic.Pointer[seam.CompatRatePublisher]
}

func (h *CompatRateHub) Set(p seam.CompatRatePublisher) {
	if h != nil && p != nil {
		h.target.Store(&p)
	}
}

// publish turns one listing into rates according to the account price source:
// listing uses each model own listed price, operator applies the typed pair to
// every listed model, unpriced withdraws the previous rates with an empty publication.
func (h *CompatRateHub) publish(accountID string, settings providerconfig.CompatSettings, models []seam.ProviderModel) (source string, count int) {
	if h == nil {
		return "", 0
	}
	var rates []seam.CompatModelRate
	switch settings.PriceSource {
	case compatdialect.PriceListing:
		source = seam.CompatRateSourceListing
		for _, m := range models {
			if m.ListedPrice != nil {
				rates = append(rates, seam.CompatModelRate{Model: m.ID, InputPerMillion: m.ListedPrice.InputPerMillion, OutputPerMillion: m.ListedPrice.OutputPerMillion})
			}
		}
	case compatdialect.PriceOperator:
		source = seam.CompatRateSourceOperator
		for _, m := range models {
			rates = append(rates, seam.CompatModelRate{Model: m.ID, InputPerMillion: settings.OperatorPrice.InputPerMillion, OutputPerMillion: settings.OperatorPrice.OutputPerMillion})
		}
	default:
		source = "unpriced"
	}
	if p := h.target.Load(); p != nil {
		(*p).PublishCompatRates(accountID, source, rates)
	}
	return source, len(rates)
}
