package message

import "github.com/jeffpierce/gormlin/internal/seam"

func (a *Authority) receiptBilling(job *dispatchJob) seam.Billing {
	b := unobservedBilling()
	if m := job.provider.metadata; job.provider.hasMetadata {
		b.BillingLaneID = m.BillingLaneID
		b.IntendedClass = m.IntendedClass
		b.IntendedLane = m.IntendedClass
		b.EvidenceKind = "intended_lane_only"
	}
	return b
}

// attemptModelRoute names the admitted attempt's model and route for the Palace
// writer stamp: the vendor model id, and "<route type>/<route instance>".
func attemptModelRoute(binding seam.BindingCoordinate) (model, route string) {
	if binding.RouteTypeID != "" || binding.RouteInstanceID != "" {
		route = string(binding.RouteTypeID) + "/" + string(binding.RouteInstanceID)
	}
	return binding.VendorModelID, route
}
