package pricing

import (
	"github.com/jeffpierce/gormlin/internal/provider/openai/documentedlimits"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Band names a request can be priced in. A banded model bills the WHOLE
// request at one band, chosen by that request's own input tokens (cached
// input included): OpenAI's pricing page defines "Short context: ≤272K input
// tokens. Long context: >272K input tokens", and its model pages say prompts
// over 272K input tokens are priced higher "for the full request". A turn
// summed over several requests is banded per request (calculate_turn.go).
const (
	bandShort           = "short_context"
	bandLong            = "long_context"
	bandUnbanded        = "unbanded"
	bandInputUnobserved = "input_unobserved"
	bandBasis           = "request_input_tokens"
	// bandUnresolved marks a rate row whose band could not be joined or
	// whose published sources disagree; bandNoThreshold is a request whose
	// banded rows carry no published threshold.
	bandUnresolved  = "context_split_unresolved"
	bandNoThreshold = "unresolved"
)

// requestBand is the band one request falls in. documentedOnly means the
// snapshot carries no band for a model whose OpenAI page documents a
// long-context tier, so the threshold came from documentedlimits and a long
// request cannot be priced from this snapshot's single-rate rows.
type requestBand struct {
	name           string
	threshold      *int64
	documentedOnly bool
	// above is true when the request's input is over threshold (the higher band).
	above bool
	// input is the one request's input size the band rows are matched
	// against; nil when it was not observed.
	input *int64
}

// bandFor decides the band of a request with the given input size from the
// snapshot rows for the exact model and tier, independent of whether each
// category has a price.
func bandFor(request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot, input *int64) requestBand {
	band := bandOfRows(request, snapshot, input)
	band.input = input
	return band
}

func bandOfRows(request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot, input *int64) requestBand {
	unbanded, unbounded, matched := false, false, false
	var exceeded *seam.PricingRate
	for i := range snapshot.Rates {
		rate := &snapshot.Rates[i]
		if !rateMatchesRequest(rate, request) {
			continue
		}
		matched = true
		switch {
		case rate.ContextBand == "":
			unbanded = true
			continue
		case rate.ContextMinInclusive == nil && rate.ContextMaxExclusive == nil:
			unbounded = true
			continue
		}
		if input == nil {
			return requestBand{name: bandInputUnobserved}
		}
		total := *input
		if rate.ContextMaxExclusive != nil && total >= *rate.ContextMaxExclusive {
			exceeded = rate
			continue
		}
		if rate.ContextMinInclusive != nil && total < *rate.ContextMinInclusive {
			continue
		}
		return requestBand{name: rate.ContextBand, threshold: rateThreshold(rate), above: rate.ContextMinInclusive != nil}
	}
	switch {
	case exceeded != nil:
		return requestBand{name: bandLong, threshold: rateThreshold(exceeded), above: true}
	case unbounded:
		return requestBand{name: bandNoThreshold}
	case unbanded:
		return documentedBand(request, input)
	case !matched:
		return requestBand{}
	}
	return requestBand{name: bandUnbanded}
}

// documentedBand covers snapshots taken before the published bands were
// parsed: OpenAI documents a whole-request long-context tier for the model,
// but the snapshot holds only one rate. Below the tier that rate is the short
// rate; above it the snapshot has no price and the receipt says so.
func documentedBand(request seam.PricingEstimateRequest, input *int64) requestBand {
	if request.VendorID != "openai" {
		return requestBand{name: bandUnbanded}
	}
	limit, ok := documentedlimits.InputTokenLimit(request.VendorModelID)
	if !ok || limit.PriceTierInputTokens <= 0 {
		return requestBand{name: bandUnbanded}
	}
	if input == nil {
		return requestBand{name: bandInputUnobserved, documentedOnly: true}
	}
	tier := limit.PriceTierInputTokens
	band := requestBand{name: bandShort, threshold: &tier, documentedOnly: true}
	if *input > tier {
		band.name, band.above = bandLong, true
	}
	return band
}

// rateThreshold is the largest input still billed below the band's upper
// edge (short band) or below the band itself (long band).
func rateThreshold(rate *seam.PricingRate) *int64 {
	switch {
	case rate.ContextMaxExclusive != nil:
		v := *rate.ContextMaxExclusive - 1
		return &v
	case rate.ContextMinInclusive != nil:
		v := *rate.ContextMinInclusive - 1
		return &v
	}
	return nil
}

func rateMatchesRequest(rate *seam.PricingRate, request seam.PricingEstimateRequest) bool {
	if request.VendorID == "ollama" {
		return ollamaRateMatchesModel(rate, request.VendorModelID) && rate.ServiceTier == request.ServiceTier
	}
	if compatEveryModelRate(rate, request) {
		return true
	}
	if rate.VendorID != request.VendorID || rate.VendorModelID == "" || rate.VendorModelID != request.VendorModelID || rate.ServiceTier != request.ServiceTier {
		return false
	}
	if rate.VendorID == "anthropic" && (rate.ModelObservationID == "" || rate.ModelDisplayName != request.ModelDisplayName) {
		return false
	}
	return true
}
