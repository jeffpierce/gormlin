package bridge

import (
	"math/big"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type usageGroupKey struct{ dimension, id, kind string }

// usageGroupSums values the summary's provider/agent/session/lane groups with
// the same per-attempt outcomes as the model rows. One row per group and
// kind; priced attempts in a second currency make the row's amount unknown
// instead of adding unlike money.
type usageGroupSums struct {
	sums  map[usageGroupKey]*usageModelSum
	mixed map[usageGroupKey]bool
}

func newUsageGroupSums() *usageGroupSums {
	return &usageGroupSums{sums: make(map[usageGroupKey]*usageModelSum), mixed: make(map[usageGroupKey]bool)}
}

// add files one attempt under each group identity used by the usage summary
// (internal/usage/query.go): vendor ID, standing agent ID, conversation ID and
// intended lane.
func (s *usageGroupSums) add(view seam.UsageAttemptView, kind string, value usageAttemptValue) {
	a := view.Attribution
	for _, key := range []usageGroupKey{
		{seam.UsageGroupProvider, a.Metadata.VendorID, kind},
		{seam.UsageGroupAgent, string(a.StandingAgentID), kind},
		{seam.UsageGroupSession, string(a.ConversationID), kind},
		{seam.UsageGroupLane, a.Metadata.IntendedClass, kind},
	} {
		sum := s.sums[key]
		if sum == nil {
			sum = &usageModelSum{row: seam.UsageModelValuation{Kind: kind, ValuedSubtotal: "0", Coverage: "unavailable"},
				sum: exactUsageAmount{units: new(big.Int)}, reasons: make(map[string]struct{}), vendors: make(map[string]bool), rateVendors: make(map[string]bool), complete: true}
			s.sums[key] = sum
		}
		if a.Metadata.VendorID != "" {
			sum.vendors[a.Metadata.VendorID] = true
		}
		if value.priced && value.amount != "" && value.currency != "" && kind == seam.PricingEstimatedAPI && a.Metadata.IntendedClass != "local" {
			if vendor, ok := seam.PricingSourceVendorID(a.Metadata.VendorID); ok {
				sum.rateVendors[vendor] = true
			}
		}
		if value.priced && value.currency != "" {
			if sum.row.Currency == "" {
				sum.row.Currency = value.currency
			} else if sum.row.Currency != value.currency {
				s.mixed[key] = true
			}
		}
		sum.apply(value)
	}
}

func (s *usageGroupSums) rows() []seam.UsageGroupValuation {
	out := make([]seam.UsageGroupValuation, 0, len(s.sums))
	for key, sum := range s.sums {
		row := seam.UsageGroupValuation{Dimension: key.dimension, ID: key.id, Kind: key.kind, Currency: sum.row.Currency,
			AttemptCount: sum.row.AttemptCount, ValuedAttempts: sum.row.ValuedAttempts, UnpricedAttempts: sum.row.UnpricedAttempts,
			PartialAttempts: sum.row.PartialAttempts, EstimatedAttempts: sum.row.EstimatedAttempts, ValuedSubtotal: sum.sum.String(), Coverage: "unavailable", VendorIDs: sortedVendorIDs(sum.vendors),
			RateVendorIDs: sortedVendorIDs(sum.rateVendors)}
		if s.mixed[key] {
			// Unlike currencies are never added: no subtotal, no amount.
			sum.reasons["mixed_currency"] = struct{}{}
			row.Currency, row.ValuedSubtotal, row.ValuedAttempts, row.PartialAttempts, row.EstimatedAttempts = "", "0", 0, 0, 0
			row.UnpricedAttempts = row.AttemptCount
		}
		row.UnpricedReasons = sortedUsageValuationReasons(sum.reasons)
		if row.ValuedAttempts > 0 {
			row.Coverage = "partial"
		}
		if !s.mixed[key] && sum.complete && row.UnpricedAttempts == 0 && row.ValuedAttempts == row.AttemptCount && row.Currency != "" {
			amount := row.ValuedSubtotal
			row.Amount, row.Coverage = &amount, "complete"
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Dimension != b.Dimension {
			return a.Dimension < b.Dimension
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return a.Kind < b.Kind
	})
	return out
}

func sortedVendorIDs(vendors map[string]bool) []string {
	result := make([]string, 0, len(vendors))
	for vendor := range vendors {
		result = append(result, vendor)
	}
	sort.Strings(result)
	return result
}
