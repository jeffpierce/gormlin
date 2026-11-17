package pricing

import "github.com/jeffpierce/gormlin/internal/seam"

// Bases a summed turn's band can be decided on (seam.PricingEstimate
// ContextBandBasis). A request priced alone keeps bandBasis.
const (
	basisLastRequest  = "last_request_input_tokens"
	basisTurnBound    = "turn_input_bound"
	basisSizeUnreport = "request_size_unreported"
	// Missing-category reasons for a turn whose requests' bands the record
	// cannot tell apart. The turn's tokens are still priced; the reason says
	// which share may belong to a request in the higher band.
	reasonEarlierRequestsUnknown = "earlier_requests_context_band_unknown"
	reasonRequestSizeUnreported  = "request_size_unreported_context_band_unknown"
)

// turnPart is a share of the turn's counters priced in one request band.
type turnPart struct {
	request seam.PricingEstimateRequest // Counters are this share's
	band    requestBand
	images  bool // the turn's generated images are priced with this share
}

type bandPlan struct {
	parts       []turnPart
	band        requestBand // the receipt's band
	basis       string
	decidedFrom *int64 // the request input size the receipt's band came from
	missing     []string
}

// planBands decides which band each of the request's tokens are priced in.
// Long-context pricing is per request: a request whose own input is over the
// threshold is billed in full at the higher rate. Counters of one request
// are priced in that request's band. Counters summed over a native turn are
// never treated as one request: the band comes from the turn's single-request
// sizes, and the higher rate applies only to tokens attributable to a request
// known to be above the threshold.
func planBands(request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot) bandPlan {
	if request.SummedTurn == nil {
		band := bandFor(request, snapshot, request.Counters.InputTokens)
		plan := bandPlan{parts: []turnPart{{request: request, band: band, images: true}}, band: band}
		if band.name == bandShort || band.name == bandLong {
			plan.basis, plan.decidedFrom = bandBasis, request.Counters.InputTokens
		}
		return plan
	}
	return planSummedTurn(request, snapshot)
}

func planSummedTurn(request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot) bandPlan {
	turn := request.Counters
	var last *seam.UsageCounters
	if request.SummedTurn.LastRequest != nil && request.SummedTurn.LastRequest.InputTokens != nil {
		last = request.SummedTurn.LastRequest
	}
	whole := func(band requestBand, basis string, from *int64, missing ...string) bandPlan {
		plan := bandPlan{parts: []turnPart{{request: request, band: band, images: true}}, band: band, missing: missing}
		if band.threshold != nil {
			plan.basis, plan.decidedFrom = basis, from
		}
		return plan
	}
	if last == nil {
		// No single request's size was reported. The turn's whole input
		// bounds every request in it; above the threshold nothing is known.
		bound := bandFor(request, snapshot, turn.InputTokens)
		if !bound.above {
			return whole(bound, basisTurnBound, turn.InputTokens)
		}
		standard := bandFor(request, snapshot, intPtr(0))
		return whole(standard, basisSizeUnreport, nil, reasonRequestSizeUnreported)
	}
	lastBand := bandFor(request, snapshot, last.InputTokens)
	if !lastBand.above {
		// No request in the turn is known to be above the threshold: the
		// standard band applies to the whole turn's tokens.
		return whole(lastBand, basisLastRequest, last.InputTokens)
	}
	attributed, rest := splitLastRequest(turn, *last)
	if !hasTokens(rest) {
		return whole(lastBand, basisLastRequest, last.InputTokens)
	}
	plan := bandPlan{band: lastBand, basis: basisLastRequest, decidedFrom: last.InputTokens}
	plan.parts = append(plan.parts, turnPart{request: withCounters(request, attributed), band: lastBand, images: true})
	// Every other request in the turn is at most the rest's whole input.
	restBand := bandFor(request, snapshot, rest.InputTokens)
	if restBand.above || restBand.name == bandInputUnobserved {
		restBand = bandFor(request, snapshot, intPtr(0))
		plan.missing = append(plan.missing, reasonEarlierRequestsUnknown)
	}
	plan.parts = append(plan.parts, turnPart{request: withCounters(request, rest), band: restBand})
	return plan
}

// splitLastRequest attributes to the last request what the turn's counters
// can hold of it (never more than the turn counted) and leaves the rest to
// the turn's other requests. A counter the last request did not report is
// left entirely to the rest.
func splitLastRequest(turn, last seam.UsageCounters) (attributed, rest seam.UsageCounters) {
	pairs := []struct{ turn, last, attributed, rest **int64 }{
		{&turn.InputTokens, &last.InputTokens, &attributed.InputTokens, &rest.InputTokens},
		{&turn.OutputTokens, &last.OutputTokens, &attributed.OutputTokens, &rest.OutputTokens},
		{&turn.CacheReadTokens, &last.CacheReadTokens, &attributed.CacheReadTokens, &rest.CacheReadTokens},
		{&turn.CacheWriteTokens, &last.CacheWriteTokens, &attributed.CacheWriteTokens, &rest.CacheWriteTokens},
		{&turn.CacheWrite5mTokens, &last.CacheWrite5mTokens, &attributed.CacheWrite5mTokens, &rest.CacheWrite5mTokens},
		{&turn.CacheWrite1hTokens, &last.CacheWrite1hTokens, &attributed.CacheWrite1hTokens, &rest.CacheWrite1hTokens},
		{&turn.ReasoningTokens, &last.ReasoningTokens, &attributed.ReasoningTokens, &rest.ReasoningTokens},
		{&turn.TotalTokens, &last.TotalTokens, &attributed.TotalTokens, &rest.TotalTokens},
	}
	for _, p := range pairs {
		t, l := *p.turn, *p.last
		switch {
		case t == nil:
		case l == nil || *l < 0:
			*p.rest = intPtr(*t)
		default:
			share := min(*t, *l)
			*p.attributed, *p.rest = intPtr(share), intPtr(*t-share)
		}
	}
	return attributed, rest
}

func hasTokens(c seam.UsageCounters) bool {
	for _, v := range []*int64{c.InputTokens, c.OutputTokens, c.CacheReadTokens, c.CacheWriteTokens, c.CacheWrite5mTokens, c.CacheWrite1hTokens} {
		if v != nil && *v != 0 {
			return true
		}
	}
	return false
}

func withCounters(request seam.PricingEstimateRequest, counters seam.UsageCounters) seam.PricingEstimateRequest {
	request.Counters = counters
	request.CacheWrite5mTokens, request.CacheWrite1hTokens = counters.CacheWrite5mTokens, counters.CacheWrite1hTokens
	return request
}
