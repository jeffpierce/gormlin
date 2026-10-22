package bridge

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestUsageGroupSeparatesPartialFromUnpriced protects partial_attempts on the
// group wire: the Usage dialog's Cost cell reads unpriced_attempts minus
// partial_attempts as "no usable estimate", so a partially priced attempt that
// was valued must be counted there and an unpriced one must not.
func TestUsageGroupSeparatesPartialFromUnpriced(t *testing.T) {
	subtotal, usd := "0.10", "USD"
	views := []seam.UsageAttemptView{
		windowView("partial", "openai", "gpt-6-luna", "metered-api"),
		windowView("none", "openai", "gpt-6-luna", "metered-api"),
	}
	views[1].Attribution.SelectedBinding = views[0].Attribution.SelectedBinding
	values := windowValuatorStub{values: map[seam.OpaqueID]seam.UsageAttemptValuation{
		"partial": {AttemptID: "partial", State: seam.UsageValuationEstimated, Kind: seam.PricingEstimatedAPI,
			Estimate: &seam.PricingEstimate{AttemptID: "partial", VendorID: "openai", AccountID: "acct-partial",
				RouteInstanceID: "route-partial", VendorModelID: "gpt-6-luna", Kind: seam.PricingEstimatedAPI,
				ValuedSubtotal: &subtotal, Currency: &usd, Coverage: "partial", MissingCategories: []string{"cache_write"}}},
		"none": {AttemptID: "none", State: seam.UsageValuationUnavailable, Reason: "no_successful_pricing_snapshot"},
	}}
	reply := seam.UsageSummaryReply{WindowStart: time.Now().Add(-time.Hour), WindowEnd: time.Now(), Revision: "1"}
	result, reason := buildUsageWindowValuation(context.Background(), windowUsageStub{views}, values, reply)
	if reason != "" || result == nil {
		t.Fatalf("window valuation failed: %q", reason)
	}
	if total := result.EstimatedAPICost; total == nil || total.PartialAttempts != 1 || total.UnpricedAttempts != 2 {
		t.Fatalf("window total does not separate partial from unpriced: %+v", total)
	}
	partialModels := 0
	for _, model := range result.Models { // rows split by currency: the unpriced one has none
		partialModels += model.PartialAttempts
		if model.Currency == usd && (model.PartialAttempts != 1 || model.ValuedAttempts != 1 || model.UnpricedAttempts != 1) {
			t.Fatalf("model row does not separate partial from unpriced: %+v", model)
		}
	}
	if partialModels != 1 {
		t.Fatalf("model rows count %d partial attempts, want 1: %+v", partialModels, result.Models)
	}
	for _, row := range result.Groups {
		if row.Dimension != seam.UsageGroupProvider || row.ID != "openai" {
			continue
		}
		if row.AttemptCount != 2 || row.ValuedAttempts != 1 || row.PartialAttempts != 1 || row.UnpricedAttempts != 2 ||
			row.ValuedSubtotal != "0.1" || row.Amount != nil || row.Coverage != "partial" {
			t.Fatalf("partial and unpriced attempts not separable: %+v", row)
		}
		return
	}
	t.Fatalf("openai provider group missing: %+v", result.Groups)
}
