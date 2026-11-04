package bridge

import (
	"context"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const usageValuationBatchSize = 200

type usageModelKey struct {
	vendor, account, route, model, class, kind, tier, currency string
}

type usageModelSum struct {
	row         seam.UsageModelValuation
	sum         exactUsageAmount
	reasons     map[string]struct{}
	vendors     map[string]bool
	rateVendors map[string]bool
	complete    bool
}

type exactUsageAmount struct {
	units *big.Int
	scale int
}

func buildUsageWindowValuation(ctx context.Context, reader seam.UsageReader, valuator seam.UsageValuator, reply seam.UsageSummaryReply) (*seam.UsageWindowValuation, string) {
	if valuator == nil {
		return nil, "published_pricing_authority_unavailable"
	}
	capturedValuator, ok := valuator.(seam.UsageCapturedValuator)
	if !ok {
		return nil, "captured_attempt_valuation_unavailable"
	}
	windowReader, ok := reader.(seam.UsageWindowAttemptReader)
	if !ok {
		return nil, "full_window_usage_reader_unavailable"
	}
	views, err := windowReader.AttemptsInWindow(ctx, reply.Filter, reply.WindowStart, reply.WindowEnd, reply.Revision)
	if err != nil {
		return nil, "full_window_attempts_unavailable"
	}
	out := &seam.UsageWindowValuation{ObservedAt: time.Now().UTC(), Models: []seam.UsageModelValuation{}}
	values := make(map[seam.OpaqueID]seam.UsageAttemptValuation, len(views))
	for start := 0; start < len(views); start += usageValuationBatchSize {
		end := start + usageValuationBatchSize
		if end > len(views) {
			end = len(views)
		}
		priced, priceErr := capturedValuator.ValueCapturedAttempts(ctx, views[start:end])
		if priceErr != nil {
			return nil, "full_window_pricing_unavailable"
		}
		for _, value := range priced.Attempts {
			if _, exists := values[value.AttemptID]; exists {
				return nil, "duplicate_full_window_valuation"
			}
			values[value.AttemptID] = value
		}
	}
	groups := make(map[usageModelKey]*usageModelSum)
	summary := newUsageGroupSums()
	for _, view := range views {
		key, displayName, value, eligible := valueUsageAttempt(view, values)
		if !eligible {
			continue
		}
		group := groups[key]
		if group == nil {
			group = &usageModelSum{row: seam.UsageModelValuation{VendorID: key.vendor, AccountID: seam.OpaqueID(key.account), RouteInstanceID: seam.OpaqueID(key.route), VendorModelID: key.model, ModelDisplayName: displayName, IntendedClass: key.class, Kind: key.kind, ServiceTier: key.tier, Currency: key.currency, ValuedSubtotal: "0", Coverage: "unavailable"}, sum: exactUsageAmount{units: new(big.Int)}, reasons: make(map[string]struct{}), complete: true}
			groups[key] = group
		}
		group.apply(value)
		summary.add(view, key.kind, value)
	}
	out.Groups = summary.rows()
	for _, group := range groups {
		group.row.UnpricedReasons = sortedUsageValuationReasons(group.reasons)
		group.row.ValuedSubtotal = group.sum.String()
		if group.row.ValuedAttempts > 0 {
			group.row.Coverage = "partial"
		}
		if group.complete && group.row.UnpricedAttempts == 0 && group.row.ValuedAttempts == group.row.AttemptCount && group.row.Currency != "" {
			amount := group.row.ValuedSubtotal
			group.row.Amount = &amount
			group.row.Coverage = "complete"
		}
		out.Models = append(out.Models, group.row)
	}
	sort.Slice(out.Models, func(i, j int) bool {
		a, b := out.Models[i], out.Models[j]
		if a.VendorID != b.VendorID {
			return a.VendorID < b.VendorID
		}
		if a.VendorModelID != b.VendorModelID {
			return a.VendorModelID < b.VendorModelID
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.ServiceTier != b.ServiceTier {
			return a.ServiceTier < b.ServiceTier
		}
		if a.Currency != b.Currency {
			return a.Currency < b.Currency
		}
		if a.AccountID != b.AccountID {
			return a.AccountID < b.AccountID
		}
		return a.RouteInstanceID < b.RouteInstanceID
	})
	finishUsageTotal(out, seam.PricingEstimatedAPI)
	finishUsageTotal(out, seam.PricingAPIEquivalent)
	return out, ""
}

func finishUsageTotal(out *seam.UsageWindowValuation, kind string) {
	total := &seam.UsageValuationTotal{ValuedSubtotal: "0", Coverage: "unavailable"}
	sum := exactUsageAmount{units: new(big.Int)}
	currency := ""
	mixedCurrency := false
	for _, model := range out.Models {
		if model.Kind != kind {
			continue
		}
		total.AttemptCount += model.AttemptCount
		total.ValuedAttempts += model.ValuedAttempts
		total.UnpricedAttempts += model.UnpricedAttempts
		total.PartialAttempts += model.PartialAttempts
		total.EstimatedAttempts += model.EstimatedAttempts
		if model.Currency == "" {
			continue
		}
		if currency == "" {
			currency = model.Currency
		} else if currency != model.Currency {
			mixedCurrency = true
			continue
		}
		if model.ValuedAttempts > 0 {
			if !sum.add(model.ValuedSubtotal) {
				total.UnpricedAttempts += model.ValuedAttempts
			}
		}
	}
	if total.AttemptCount == 0 {
		return
	}
	if mixedCurrency {
		return
	}
	if currency != "" {
		total.Currency = currency
	}
	total.ValuedSubtotal = sum.String()
	if total.ValuedAttempts > 0 {
		total.Coverage = "partial"
	}
	if total.UnpricedAttempts == 0 && total.ValuedAttempts == total.AttemptCount && currency != "" {
		amount := total.ValuedSubtotal
		total.Amount = &amount
		total.Coverage = "complete"
	}
	if kind == seam.PricingEstimatedAPI {
		out.EstimatedAPICost = total
	} else {
		out.APIEquivalent = total
	}
}

func valueOf(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func (s *exactUsageAmount) add(value string) bool {
	if s.units == nil {
		s.units = new(big.Int)
	}
	parts := strings.SplitN(value, ".", 2)
	scale := 0
	digits := parts[0]
	if len(parts) == 2 {
		scale = len(parts[1])
		digits += parts[1]
	}
	term, ok := new(big.Int).SetString(digits, 10)
	if !ok || scale > 12 {
		return false
	}
	if scale > s.scale {
		s.units.Mul(s.units, usagePower10(scale-s.scale))
		s.scale = scale
	}
	if scale < s.scale {
		term.Mul(term, usagePower10(s.scale-scale))
	}
	s.units.Add(s.units, term)
	return true
}

func (s exactUsageAmount) String() string {
	if s.units == nil {
		return "0"
	}
	digits := s.units.String()
	if s.scale == 0 {
		return digits
	}
	if len(digits) <= s.scale {
		digits = strings.Repeat("0", s.scale-len(digits)+1) + digits
	}
	point := len(digits) - s.scale
	fraction := strings.TrimRight(digits[point:], "0")
	if fraction == "" {
		return digits[:point]
	}
	return digits[:point] + "." + fraction
}

func usagePower10(power int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(power)), nil)
}
