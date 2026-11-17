package pricing

import (
	"sort"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// countersScope says whether the estimate's counters are one request's own
// or a turn summed over several requests.
func countersScope(request seam.PricingEstimateRequest) string {
	if request.SummedTurn != nil {
		return "summed_turn"
	}
	return "request"
}

// lastRequestInput is the summed turn's last single request input, as the
// provider reported it.
func lastRequestInput(request seam.PricingEstimateRequest) any {
	if request.SummedTurn == nil {
		return "none"
	}
	if last := request.SummedTurn.LastRequest; last != nil {
		return tokenAttr(last.InputTokens)
	}
	return "unobserved"
}

// bandInputShares lists the input tokens (regular, cached and written)
// priced in each band, "long_context=118337,short_context=214654", when a
// turn's tokens were priced in more than one band; "" otherwise.
func bandInputShares(components []seam.PricingComponent) string {
	shares := map[string]int64{}
	for _, c := range components {
		if c.ContextBand == "" || c.ObservedTokens == nil || !inputCategory(c.Category) {
			continue
		}
		shares[c.ContextBand] += *c.ObservedTokens
	}
	if len(shares) < 2 {
		return ""
	}
	parts := make([]string, 0, len(shares))
	for band, tokens := range shares {
		parts = append(parts, band+"="+strconv.FormatInt(tokens, 10))
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func inputCategory(category string) bool {
	return category == "input" || category == "cache_read" || strings.HasPrefix(category, "cache_write")
}

func turnBandUnknown(missing []string) bool {
	for _, m := range missing {
		if m == reasonEarlierRequestsUnknown || m == reasonRequestSizeUnreported {
			return true
		}
	}
	return false
}
