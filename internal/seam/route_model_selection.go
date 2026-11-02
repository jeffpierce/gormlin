package seam

// SameRouteModelSelection compares the chosen account, route, payer, model and
// mode before a new dispatch. Configuration, resource generations, credential
// references and inventory observations are resolved by the host; they are not
// selection identity. Accepted-coordinate equality remains a separate boundary.
func SameRouteModelSelection(a, b RouteModelIntent) bool {
	return a.AccountID == b.AccountID && a.RouteInstanceID == b.RouteInstanceID &&
		a.RouteTypeID == b.RouteTypeID && a.BillingLaneID == b.BillingLaneID &&
		a.VendorModelID == b.VendorModelID && a.ExecutionMode == b.ExecutionMode &&
		a.ExplicitUnverified == b.ExplicitUnverified && a.PoolID == b.PoolID
}
