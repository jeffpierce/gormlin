package bridge

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type windowUsageStub struct{ views []seam.UsageAttemptView }

func (windowUsageStub) Summary(context.Context, seam.UsageSummaryRequest) (seam.UsageSummaryReply, error) {
	return seam.UsageSummaryReply{}, nil
}
func (s windowUsageStub) AttemptsInWindow(context.Context, seam.UsageFilter, time.Time, time.Time, string) ([]seam.UsageAttemptView, error) {
	return s.views, nil
}

type windowValuatorStub struct {
	values map[seam.OpaqueID]seam.UsageAttemptValuation
}

func (s windowValuatorStub) ValueAttempts(_ context.Context, ids []seam.OpaqueID) (seam.UsageValuationReply, error) {
	result := seam.UsageValuationReply{Attempts: make([]seam.UsageAttemptValuation, 0, len(ids))}
	for _, id := range ids {
		if value, ok := s.values[id]; ok {
			result.Attempts = append(result.Attempts, value)
		}
	}
	return result, nil
}
func (s windowValuatorStub) ValueCapturedAttempts(_ context.Context, views []seam.UsageAttemptView) (seam.UsageValuationReply, error) {
	result := seam.UsageValuationReply{Attempts: make([]seam.UsageAttemptValuation, 0, len(views))}
	for _, view := range views {
		if value, ok := s.values[view.Attribution.AttemptID]; ok {
			result.Attempts = append(result.Attempts, value)
		}
	}
	return result, nil
}

func TestFullWindowPublishedEstimateGroupsModelsAndKeepsUnknownPartial(t *testing.T) {
	views := []seam.UsageAttemptView{
		windowView("haiku", "anthropic", "claude-haiku-5-5", "metered-api"),
		windowView("openai", "openai", "gpt-6-luna", "metered-api"),
		windowView("subscription", "openai", "gpt-6-luna", "subscription"),
	}
	haikuAmount, equivalentAmount, usd := "0.00000039", "0.25", "USD"
	values := windowValuatorStub{values: map[seam.OpaqueID]seam.UsageAttemptValuation{
		"haiku":        {AttemptID: "haiku", State: seam.UsageValuationEstimated, Kind: seam.PricingEstimatedAPI, Estimate: &seam.PricingEstimate{AttemptID: "haiku", VendorID: "anthropic", AccountID: "acct-haiku", RouteInstanceID: "route-haiku", VendorModelID: "claude-haiku-5-5", ModelDisplayName: "Claude Haiku 5.5", ServiceTier: "standard", Kind: seam.PricingEstimatedAPI, Amount: &haikuAmount, ValuedSubtotal: &haikuAmount, Currency: &usd, Coverage: "complete"}},
		"openai":       {AttemptID: "openai", State: seam.UsageValuationEstimated, Kind: seam.PricingEstimatedAPI, Estimate: &seam.PricingEstimate{AttemptID: "openai", VendorID: "openai", AccountID: "acct-openai", RouteInstanceID: "route-openai", VendorModelID: "gpt-6-luna", ServiceTier: "standard", Kind: seam.PricingEstimatedAPI, Currency: &usd, Coverage: "partial", MissingCategories: []string{"no_successful_pricing_snapshot"}}},
		"subscription": {AttemptID: "subscription", State: seam.UsageValuationEstimated, Kind: seam.PricingAPIEquivalent, Estimate: &seam.PricingEstimate{AttemptID: "subscription", VendorID: "openai", AccountID: "acct-subscription", RouteInstanceID: "route-subscription", VendorModelID: "gpt-6-luna", ServiceTier: "standard", Kind: seam.PricingAPIEquivalent, Amount: &equivalentAmount, ValuedSubtotal: &equivalentAmount, Currency: &usd, Coverage: "complete"}},
	}}
	reply := seam.UsageSummaryReply{WindowStart: time.Now().Add(-time.Hour), WindowEnd: time.Now(), Revision: "9"}
	result, reason := buildUsageWindowValuation(context.Background(), windowUsageStub{views}, values, reply)
	if reason != "" || result == nil {
		t.Fatalf("window valuation failed: result=%+v reason=%q", result, reason)
	}
	if result.EstimatedAPICost == nil || result.EstimatedAPICost.ValuedSubtotal != haikuAmount || result.EstimatedAPICost.Amount != nil || result.EstimatedAPICost.UnpricedAttempts != 1 {
		t.Fatalf("metered total did not preserve partial/unpriced usage: %+v", result.EstimatedAPICost)
	}
	if result.APIEquivalent == nil || result.APIEquivalent.Amount == nil || *result.APIEquivalent.Amount != equivalentAmount {
		t.Fatalf("subscription value was not separate: %+v", result.APIEquivalent)
	}
	if len(result.Models) != 3 {
		t.Fatalf("models = %+v", result.Models)
	}
	var seenHaiku, seenUnknown, seenSubscription bool
	for _, model := range result.Models {
		switch model.VendorModelID {
		case "claude-haiku-5-5":
			seenHaiku = model.Amount != nil && *model.Amount == haikuAmount && model.AccountID == "acct-haiku" && model.RouteInstanceID == "route-haiku"
		case "gpt-6-luna":
			if model.Kind == seam.PricingAPIEquivalent {
				seenSubscription = model.Amount != nil && *model.Amount == equivalentAmount
			}
			if model.Kind == seam.PricingEstimatedAPI {
				hasSnapshotReason := false
				for _, reason := range model.UnpricedReasons {
					if reason == "no_successful_pricing_snapshot" {
						hasSnapshotReason = true
					}
				}
				seenUnknown = model.Amount == nil && model.UnpricedAttempts == 1 && model.AccountID == "acct-openai" && hasSnapshotReason
			}
		}
	}
	if !seenHaiku || !seenUnknown || !seenSubscription {
		t.Fatalf("model identities or class separation lost: %+v", result.Models)
	}
	// Summary-group rows use the summary's own group IDs and the same outcomes.
	groups := map[string]seam.UsageGroupValuation{}
	for _, row := range result.Groups {
		groups[row.Dimension+"|"+row.ID+"|"+row.Kind] = row
	}
	if row := groups["provider|anthropic|"+seam.PricingEstimatedAPI]; row.Amount == nil || *row.Amount != haikuAmount || row.Coverage != "complete" {
		t.Fatalf("anthropic provider group not valued: %+v", row)
	}
	if row := groups["provider|openai|"+seam.PricingEstimatedAPI]; row.Amount != nil || row.UnpricedAttempts != 1 || row.AttemptCount != 1 {
		t.Fatalf("partial openai estimate became a known amount: %+v", row)
	}
	if row := groups["lane|subscription|"+seam.PricingAPIEquivalent]; row.Amount == nil || *row.Amount != equivalentAmount {
		t.Fatalf("subscription lane value lost: %+v", row)
	}
}

func windowView(id, vendor, model, class string) seam.UsageAttemptView {
	return seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: seam.OpaqueID(id), Metadata: seam.UsageBindingMetadata{VendorID: vendor, IntendedClass: class}, SelectedBinding: seam.BindingCoordinate{AccountID: seam.OpaqueID("acct-" + id), RouteInstanceID: seam.OpaqueID("route-" + id), VendorModelID: model}}}
}
