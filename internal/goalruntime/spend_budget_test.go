package goalruntime

import (
	"math/big"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalSpendAggregationUsesExactDecimalsAndKeepsPartialUnknown(t *testing.T) {
	left, ok := new(big.Rat).SetString("0.10")
	if !ok {
		t.Fatal("test decimal did not parse")
	}
	right, _ := new(big.Rat).SetString("0.20")
	left.Add(left, right)
	if got := exactDecimal(left); got != "0.3" {
		t.Fatalf("exact decimal sum = %q, want 0.3", got)
	}

	amountA, amountB, currency := "0.10", "0.20", "USD"
	complete := func(id, amount string) seam.GoalAttemptAccounting {
		estimate := seam.PricingEstimate{EstimateID: seam.OpaqueID(id + "-estimate"), Kind: seam.PricingEstimatedAPI,
			Coverage: "complete", Amount: &amount, ValuedSubtotal: &amount, Currency: &currency}
		return seam.GoalAttemptAccounting{IntendedClass: "metered-api", Coverage: "complete", Valuations: []seam.UsageAttemptValuation{{Kind: seam.PricingEstimatedAPI, State: seam.UsageValuationEstimated, Estimate: &estimate}}}
	}
	full := sumEstimateKind(seam.PricingEstimatedAPI, []seam.GoalAttemptAccounting{complete("a", amountA), complete("b", amountB)}, false)
	if full.Coverage != "complete" || full.Amount == nil || *full.Amount != "0.3" || full.Currency != "USD" || len(full.EstimateIDs) != 2 {
		t.Fatalf("complete spend aggregation lost exact evidence: %#v", full)
	}
	partial := sumEstimateKind(seam.PricingEstimatedAPI, []seam.GoalAttemptAccounting{complete("a", amountA), {IntendedClass: "metered-api", Coverage: "unavailable", Valuations: []seam.UsageAttemptValuation{}}}, false)
	if partial.Coverage != "partial" || partial.Amount != nil || partial.ValuedSubtotal == nil || *partial.ValuedSubtotal != "0.1" {
		t.Fatalf("partial spend was treated as complete or discarded: %#v", partial)
	}
	actual := spendSummaries([]seam.GoalAttemptAccounting{complete("a", amountA)}, false)[2]
	if actual.Kind != "actual_billed_cost" || actual.Amount != nil || actual.Coverage != "unavailable" {
		t.Fatalf("counterfactual estimate was misrepresented as an actual bill: %#v", actual)
	}
	euro := "EUR"
	euroEstimate := seam.PricingEstimate{EstimateID: "euro", Kind: seam.PricingEstimatedAPI, Coverage: "complete", Amount: &amountB, Currency: &euro}
	mixed := sumEstimateKind(seam.PricingEstimatedAPI, []seam.GoalAttemptAccounting{complete("a", amountA), {IntendedClass: "metered-api", Coverage: "complete", Valuations: []seam.UsageAttemptValuation{{Kind: seam.PricingEstimatedAPI, Estimate: &euroEstimate}}}}, false)
	if mixed.Coverage != "unavailable" || mixed.Amount != nil || mixed.ValuedSubtotal != nil {
		t.Fatalf("mixed currencies were added into one amount: %#v", mixed)
	}
	noEffect := sumEstimateKind(seam.PricingEstimatedAPI, []seam.GoalAttemptAccounting{{IntendedClass: "metered-api", NoEffectQualified: true, Coverage: "complete"}}, false)
	if noEffect.Coverage != "complete" || noEffect.Amount == nil || *noEffect.Amount != "0" {
		t.Fatalf("qualified no-effect attempt did not contribute a known zero: %#v", noEffect)
	}
}
