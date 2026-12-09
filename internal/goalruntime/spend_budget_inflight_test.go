package goalruntime

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalSpendSettledUSDAndInflightEstimateStayPartial(t *testing.T) {
	settled := estimateAttempt("settled", "0.12", "USD", "complete")
	inflight := estimateAttempt("inflight", "", "", "unavailable")
	inflight.Valuations[0].Estimate.Amount = nil
	got := sumEstimateKind(seam.PricingEstimatedAPI, []seam.GoalAttemptAccounting{settled, inflight}, false)
	if got.Coverage != "partial" || got.Currency != "USD" || got.ValuedSubtotal == nil || *got.ValuedSubtotal != "0.12" || got.Amount != nil {
		t.Fatalf("settled subtotal with in-flight request = %#v, want partial USD 0.12", got)
	}
	if got.Reason != "1 attempt has no price yet" {
		t.Fatalf("partial reason = %q, want the in-flight attempt count", got.Reason)
	}
}

func TestGoalSpendDifferentKnownCurrenciesStayUnavailable(t *testing.T) {
	left := estimateAttempt("usd", "0.12", "USD", "complete")
	right := estimateAttempt("eur", "0.2", "EUR", "complete")
	got := sumEstimateKind(seam.PricingEstimatedAPI, []seam.GoalAttemptAccounting{left, right}, false)
	if got.Coverage != "unavailable" || got.Amount != nil || got.ValuedSubtotal != nil || got.Reason != "estimate amounts cannot be combined without one exact currency" {
		t.Fatalf("different known currencies = %#v, want unavailable", got)
	}
}

func TestGoalSpendAllInflightEstimatesStayPartialWithoutAmount(t *testing.T) {
	first := estimateAttempt("inflight-a", "", "", "unavailable")
	second := estimateAttempt("inflight-b", "", "", "unavailable")
	first.Valuations[0].Estimate.Amount = nil
	second.Valuations[0].Estimate.Amount = nil
	got := sumEstimateKind(seam.PricingEstimatedAPI, []seam.GoalAttemptAccounting{first, second}, false)
	if got.Coverage != "partial" || got.Amount != nil || got.ValuedSubtotal != nil || got.Currency != "" || got.Reason != "2 attempts have no price yet" {
		t.Fatalf("all-in-flight total = %#v, want partial with no amount", got)
	}
}

func TestSpendBudgetUsesChildViewAttemptIDsWhenMembershipsAreEmpty(t *testing.T) {
	usage := &recordedUsage{views: map[seam.OpaqueID]seam.UsageAttemptView{
		"attempt-a": spendAttemptView("attempt-a"),
	}}
	runtime := New(nil, nil)
	runtime.SetUsageReader(usage)
	runtime.SetValuator(pricedUsage{amounts: map[seam.OpaqueID]string{"attempt-a": "0.12"}})
	view := seam.GoalView{GoalID: "goal", UsageAttemptIDs: []seam.OpaqueID{"attempt-a", "attempt-a", ""}}
	got := runtime.spendBudgetObservation(context.Background(), estimatedSpendBudget(), view, time.Now())
	if got.LinkedRequests != 1 || got.Coverage != "complete" || valueOrEmpty(got.ObservedValue) != "0.12" {
		t.Fatalf("child-view fallback observation = %+v, want one linked USD attempt", got)
	}
}

func TestSpendBudgetDoesNotUnionAttemptIDsWhenMembershipsExist(t *testing.T) {
	usage := &recordedUsage{views: map[seam.OpaqueID]seam.UsageAttemptView{
		"member": spendAttemptView("member"), "extra": spendAttemptView("extra"),
	}}
	runtime := New(nil, nil)
	runtime.SetUsageReader(usage)
	runtime.SetValuator(pricedUsage{amounts: map[seam.OpaqueID]string{"member": "0.12", "extra": "0.99"}})
	view := seam.GoalView{GoalID: "goal", UsageAttemptIDs: []seam.OpaqueID{"extra"},
		UsageMemberships: []seam.GoalUsageMembership{{AttemptID: "member", WorkRole: "primary"}}}
	got := runtime.spendBudgetObservation(context.Background(), estimatedSpendBudget(), view, time.Now())
	if got.LinkedRequests != 1 || valueOrEmpty(got.ObservedValue) != "0.12" {
		t.Fatalf("membership-priority observation = %+v, want only the member attempt", got)
	}
}

func estimateAttempt(id, amount, currency, coverage string) seam.GoalAttemptAccounting {
	estimate := &seam.PricingEstimate{EstimateID: seam.OpaqueID("estimate-" + id), Kind: seam.PricingEstimatedAPI, Coverage: coverage}
	if amount != "" {
		estimate.Amount = &amount
	}
	if currency != "" {
		estimate.Currency = &currency
	}
	return seam.GoalAttemptAccounting{IntendedClass: providerconfig.BillingMeteredAPI, Coverage: coverage,
		Valuations: []seam.UsageAttemptValuation{{Kind: seam.PricingEstimatedAPI, Estimate: estimate}}}
}

func spendAttemptView(id seam.OpaqueID) seam.UsageAttemptView {
	view := counted(string(id), 0, 0, 10, 1)
	view.Attribution.Metadata = seam.UsageBindingMetadata{IntendedClass: providerconfig.BillingMeteredAPI, VendorID: "openai"}
	return view
}

func estimatedSpendBudget() seam.GoalBudget {
	return seam.GoalBudget{BudgetID: "spend", Kind: seam.GoalBudgetSpend, Basis: seam.GoalBudgetEstimatedAPICost, Unit: "USD", Limit: "1"}
}
