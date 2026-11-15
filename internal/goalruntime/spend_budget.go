package goalruntime

import (
	"context"
	"math/big"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func spendSummaries(attempts []seam.GoalAttemptAccounting, hasUnallocated bool) []seam.GoalSpendAccounting {
	return []seam.GoalSpendAccounting{
		sumEstimateKind("api_equivalent", attempts, hasUnallocated),
		sumEstimateKind("estimated_api_cost", attempts, hasUnallocated),
		{Kind: "actual_billed_cost", Coverage: "unavailable", Reason: "matching provider billing evidence is not composed", EstimateIDs: []seam.OpaqueID{}},
	}
}

func sumEstimateKind(kind string, attempts []seam.GoalAttemptAccounting, hasUnallocated bool) seam.GoalSpendAccounting {
	out := seam.GoalSpendAccounting{Kind: kind, Coverage: "unavailable", EstimateIDs: []seam.OpaqueID{}}
	var total big.Rat
	hasAmount, complete, relevant := false, !hasUnallocated, false
	allNoEffect := true
	currencyConflict := false
	currency := ""
	vendors := make(map[string]bool)
	for _, attempt := range attempts {
		applicable, uncertain := estimateApplicability(kind, attempt)
		if !applicable && !uncertain {
			continue
		}
		relevant = true
		if attempt.VendorID != "" {
			vendors[attempt.VendorID] = true
		}
		if attempt.NoEffectQualified {
			continue
		}
		if uncertain || attempt.Coverage != "complete" {
			complete = false
		}
		allNoEffect = false
		found := false
		for _, valuation := range attempt.Valuations {
			if valuation.Kind != kind || valuation.Estimate == nil {
				continue
			}
			found = true
			estimate := valuation.Estimate
			out.EstimateIDs = append(out.EstimateIDs, estimate.EstimateID)
			if estimate.Currency != nil {
				if currency == "" {
					currency = *estimate.Currency
				} else if currency != *estimate.Currency {
					complete = false
					currencyConflict = true
					out.Reason = "estimate currencies differ"
				}
			} else {
				complete = false
				currencyConflict = true
				out.Reason = "estimate currency is unavailable"
			}
			amount := estimate.ValuedSubtotal
			if amount == nil {
				amount = estimate.Amount
			}
			if amount != nil {
				value, ok := new(big.Rat).SetString(*amount)
				if ok && value.Sign() >= 0 {
					total.Add(&total, value)
					hasAmount = true
				} else {
					complete = false
				}
			}
			if estimate.Coverage != "complete" || estimate.Amount == nil || estimate.Currency == nil {
				complete = false
			}
		}
		if !found {
			complete = false
		}
	}
	for vendor := range vendors {
		out.VendorIDs = append(out.VendorIDs, vendor)
	}
	sort.Strings(out.VendorIDs)
	if !relevant {
		if hasUnallocated {
			out.Coverage, out.Reason = "partial", "unallocated usage could include attempts relevant to this estimate"
		} else {
			out.Coverage, out.Reason = "not_applicable", "no attributed attempts use this billing class"
		}
		return out
	}
	if currencyConflict {
		out.Coverage = "unavailable"
		out.Reason = "estimate amounts cannot be combined without one exact currency"
		return out
	}
	if complete && allNoEffect {
		zero := "0"
		out.Amount, out.ValuedSubtotal, out.Coverage = &zero, &zero, "complete"
		return out
	}
	if hasAmount {
		subtotal := exactDecimal(&total)
		out.ValuedSubtotal = &subtotal
	}
	out.Currency = currency
	if complete && hasAmount {
		amount := exactDecimal(&total)
		out.Amount = &amount
		out.Coverage = "complete"
		out.Reason = ""
	} else {
		out.Coverage = "partial"
		if out.Reason == "" {
			out.Reason = "one or more attributed attempts lack a complete immutable estimate"
		}
	}
	return out
}

func estimateApplicability(kind string, attempt seam.GoalAttemptAccounting) (applicable, uncertain bool) {
	switch attempt.IntendedClass {
	case providerconfig.BillingSubscription:
		switch kind {
		case "api_equivalent":
			return true, false
		case "estimated_api_cost":
			if ollamaPricingVendor(attempt.VendorID) {
				return true, false
			}
			if attempt.VendorID == "" {
				return false, true
			}
		}
	case providerconfig.BillingMeteredAPI:
		return kind == "estimated_api_cost", false
	case providerconfig.BillingLocal:
		if kind != "estimated_api_cost" {
			return false, false
		}
		if attempt.VendorID == "" {
			return false, true
		}
		return ollamaPricingVendor(attempt.VendorID), false
	default:
		// Missing or unrecognized billing identity cannot prove that a
		// potentially chargeable attempt is irrelevant to this estimate.
		return true, true
	}
	return false, false
}

func ollamaPricingVendor(vendor string) bool {
	source, ok := seam.PricingSourceVendorID(vendor)
	return ok && source == seam.PricingSourceOllama
}

func exactDecimal(value *big.Rat) string {
	den := new(big.Int).Set(value.Denom())
	two, five := big.NewInt(2), big.NewInt(5)
	countTwo, countFive := 0, 0
	rem := new(big.Int)
	for {
		q := new(big.Int)
		q.QuoRem(den, two, rem)
		if rem.Sign() != 0 {
			break
		}
		den = q
		countTwo++
	}
	for {
		q := new(big.Int)
		q.QuoRem(den, five, rem)
		if rem.Sign() != 0 {
			break
		}
		den = q
		countFive++
	}
	if den.Cmp(big.NewInt(1)) != 0 {
		return value.RatString()
	}
	scale := countTwo
	if countFive > scale {
		scale = countFive
	}
	scaled := new(big.Int).Set(value.Num())
	if scale > countTwo {
		scaled.Mul(scaled, new(big.Int).Exp(two, big.NewInt(int64(scale-countTwo)), nil))
	}
	if scale > countFive {
		scaled.Mul(scaled, new(big.Int).Exp(five, big.NewInt(int64(scale-countFive)), nil))
	}
	negative := scaled.Sign() < 0
	digits := new(big.Int).Abs(scaled).String()
	for len(digits) <= scale {
		digits = "0" + digits
	}
	if scale > 0 {
		digits = digits[:len(digits)-scale] + "." + digits[len(digits)-scale:]
	}
	if scale > 0 {
		for len(digits) > 0 && digits[len(digits)-1] == '0' {
			digits = digits[:len(digits)-1]
		}
		if len(digits) > 0 && digits[len(digits)-1] == '.' {
			digits = digits[:len(digits)-1]
		}
	}
	if negative {
		return "-" + digits
	}
	return digits
}

func (r *Runtime) spendBudgetObservation(ctx context.Context, selected seam.GoalBudget, view seam.GoalView, at time.Time) seam.GoalBudgetObservation {
	out := seam.GoalBudgetObservation{BudgetID: selected.BudgetID, Basis: selected.Basis, Unit: selected.Unit, State: "unavailable", Coverage: "unavailable", ObservedAt: at}
	if selected.Basis == seam.GoalBudgetActualBilledCost {
		out.Reason = "matching actual provider billing evidence is not composed"
		return out
	}
	if selected.Basis != seam.GoalBudgetEstimatedAPICost {
		out.Reason = "selected spend basis is unsupported"
		return out
	}
	if r.valuator == nil {
		out.Reason = "immutable pricing valuation is not composed"
		return out
	}
	if r.usage == nil {
		out.Reason = "canonical usage authority is not composed"
		return out
	}
	ids := membershipIDs(view.UsageMemberships)
	if len(ids) == 0 {
		out.Reason = "goal has no attributed usage attempts"
		return out
	}
	attempts, err := r.usage.AttemptsByID(ctx, ids)
	if err != nil {
		out.Reason = "canonical usage authority read failed"
		return out
	}
	capturedValuator, ok := r.valuator.(seam.UsageCapturedValuator)
	if !ok {
		out.Reason = "captured immutable pricing valuation is not composed"
		return out
	}
	valuation, err := capturedValuator.ValueCapturedAttempts(ctx, attempts)
	if err != nil {
		out.Reason = "pricing valuation read failed"
		return out
	}
	accounting := makeAccounting(view, attempts, valuation, at)
	for _, spend := range accounting.Spend {
		if spend.Kind != "estimated_api_cost" {
			continue
		}
		out.Coverage, out.Reason, out.ObservedValue = spend.Coverage, spend.Reason, spend.Amount
		out.VendorIDs = append([]string{}, spend.VendorIDs...)
		if out.ObservedValue == nil {
			out.ObservedValue = spend.ValuedSubtotal
		}
		if spend.Currency != "" && spend.Currency != selected.Unit {
			out.State, out.Coverage, out.Reason = "unavailable", "unavailable", "estimate currency does not match selected budget unit"
			return out
		}
		if spend.Coverage == "complete" && spend.Amount != nil {
			out.State = "within_limit"
		}
		return out
	}
	out.Reason = "estimated API cost evidence is unavailable"
	return out
}
