package usagevaluation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A recorded line whose request was above the threshold values with its band;
// a request below it keeps the band but is not marked above.
func TestRecordedLineValuesWithItsPriceBand(t *testing.T) {
	threshold := int64(100000)
	for _, tc := range []struct {
		name  string
		input int64
		above bool
	}{
		{"above threshold", 150000, true},
		{"below threshold", 50000, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := tc.input
			view := seam.UsageAttemptView{
				Attribution: seam.UsageAttribution{
					AttemptID: "attempt-recorded",
					SelectedBinding: seam.BindingCoordinate{AccountID: "account", RouteInstanceID: "route",
						RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", VendorModelID: "claude-haiku-5-5"},
					Metadata: seam.UsageBindingMetadata{VendorID: seam.ProviderVendorAnthropic, IntendedClass: "metered-api"},
				},
				Counters:     seam.UsageCounters{InputTokens: &input},
				RecordedCost: &seam.UsageRecordedCost{Amount: "2.00", Currency: "USD", Coverage: "complete", ContextBand: "over_100,000", ContextThresholdTokens: &threshold},
			}
			item, err := New(nil, nil, "standard").valueOne(context.Background(), view, map[estimateKey]seam.PricingEstimate{})
			if err != nil {
				t.Fatal(err)
			}
			est := item.Estimate
			if est == nil || est.ContextBand != "over_100,000" || est.ContextThresholdTokens == nil || *est.ContextThresholdTokens != 100000 {
				t.Fatalf("estimate band = %+v", est)
			}
			if est.ContextAboveThreshold != tc.above || est.ContextBandBasis != "" {
				t.Fatalf("above = %v basis = %q, want above %v and no basis for an over_N band", est.ContextAboveThreshold, est.ContextBandBasis, tc.above)
			}
		})
	}
}
