package usage

import (
	"math"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGroupsRetainAccountLaneAndUnknown(t *testing.T) {
	g := newGroupProjection()
	out := []seam.UsageGroup{}
	for i, account := range []seam.OpaqueID{"account-a", "account-b", "account-a"} {
		n := int64(i + 1)
		v := seam.UsageAttemptView{Attribution: seam.UsageAttribution{SelectedBinding: seam.BindingCoordinate{AccountID: account, RouteInstanceID: "route", RouteGeneration: 1}, Metadata: seam.UsageBindingMetadata{VendorID: "vendor", BillingLaneID: string(account)}}, Coverage: "partial", Counters: seam.UsageCounters{InputTokens: &n}}
		if err := g.add(&out, "vendor", v); err != nil {
			t.Fatal(err)
		}
	}
	if len(out) != 1 || len(out[0].Buckets) != 2 || out[0].Totals.Attempts != 3 || *out[0].Totals.Counters.InputTokens != 6 || out[0].Totals.Counters.OutputTokens != nil {
		t.Fatalf("group erased attribution or unknown: %+v", out)
	}
	if err := g.add(&out, "", seam.UsageAttemptView{Coverage: "unavailable"}); err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[1].ID != "" || out[1].Totals.UnobservedAttempts != 1 || out[1].Totals.Counters.TotalTokens != nil {
		t.Fatal("unknown group fabricated identity/count")
	}
	max := int64(math.MaxInt64)
	overflow := newGroupProjection()
	rows := []seam.UsageGroup{}
	v := seam.UsageAttemptView{Counters: seam.UsageCounters{InputTokens: &max}}
	if err := overflow.add(&rows, "vendor", v); err != nil {
		t.Fatal(err)
	}
	if err := overflow.add(&rows, "vendor", v); err == nil {
		t.Fatal("group overflow silently accepted")
	}
}
