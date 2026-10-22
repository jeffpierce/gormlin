package message

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSameProviderRetryBindingRequiresSamePayerAndRoute(t *testing.T) {
	accepted := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteTypeID: "route-type",
		RouteInstanceID: "route-instance", RouteGeneration: 3, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	if !sameProviderRetryBinding(accepted, accepted) {
		t.Fatal("identical provider binding was not retained")
	}
	for name, changed := range map[string]seam.BindingCoordinate{
		"account":          func() seam.BindingCoordinate { b := accepted; b.AccountID = "other-account"; return b }(),
		"model binding":    func() seam.BindingCoordinate { b := accepted; b.ModelBindingID = "other-binding"; return b }(),
		"route type":       func() seam.BindingCoordinate { b := accepted; b.RouteTypeID = "other-route-type"; return b }(),
		"route instance":   func() seam.BindingCoordinate { b := accepted; b.RouteInstanceID = "other-route"; return b }(),
		"route generation": func() seam.BindingCoordinate { b := accepted; b.RouteGeneration++; return b }(),
		"model":            func() seam.BindingCoordinate { b := accepted; b.VendorModelID = "other-model"; return b }(),
	} {
		t.Run(name, func(t *testing.T) {
			if sameProviderRetryBinding(accepted, changed) {
				t.Fatalf("changed %s was accepted for a same-route retry", name)
			}
		})
	}
}

func TestSameProviderRetryBillingLaneRequiresSamePayer(t *testing.T) {
	if !sameProviderRetryBillingLane("lane-a", "lane-a", "lane-a") {
		t.Fatal("identical provider billing lane was not retained")
	}
	for name, lanes := range map[string][3]string{
		"usage metadata": {"lane-a", "lane-b", "lane-a"},
		"route model":    {"lane-a", "lane-a", "lane-b"},
	} {
		t.Run(name, func(t *testing.T) {
			if sameProviderRetryBillingLane(lanes[0], lanes[1], lanes[2]) {
				t.Fatalf("changed %s billing lane was accepted for a same-payer retry", name)
			}
		})
	}
}
