package seam

// UsagePolicyScope is the immutable accounting coordinate of one attribution.
// Generations qualify provenance but do not create another accounting lane.
func UsagePolicyScope(a UsageAttribution) RequestLimitScope {
	b := a.SelectedBinding
	scope := RequestLimitScope{AccountID: string(b.AccountID), RouteInstanceID: string(b.RouteInstanceID),
		BillingLaneID: a.Metadata.BillingLaneID, IntendedClass: a.Metadata.IntendedClass}
	if a.SelectedRouteModel != nil {
		scope.VendorModelID, scope.ExecutionMode = a.SelectedRouteModel.VendorModelID, a.SelectedRouteModel.ExecutionMode
	} else {
		scope.ModelBindingID = string(b.ModelBindingID)
	}
	return scope
}

// UsageMatchesPolicyScope also matches a route/model rule to retained legacy
// binding attempts on that exact account, route, model, mode and payer. The
// compatibility binding ID is not part of a route/model accounting coordinate.
func UsageMatchesPolicyScope(a UsageAttribution, scope RequestLimitScope) bool {
	if scope.ModelBindingID != "" {
		return UsagePolicyScope(a) == scope
	}
	b := a.SelectedBinding
	model, mode := b.VendorModelID, b.ExecutionMode
	if a.SelectedRouteModel != nil {
		model, mode = a.SelectedRouteModel.VendorModelID, a.SelectedRouteModel.ExecutionMode
	}
	return scope.VendorModelID != "" && string(b.AccountID) == scope.AccountID &&
		string(b.RouteInstanceID) == scope.RouteInstanceID && model == scope.VendorModelID &&
		mode == scope.ExecutionMode && a.Metadata.BillingLaneID == scope.BillingLaneID &&
		SameLaneClass(scope.IntendedClass, a.Metadata.IntendedClass)
}

// SameLaneClass says whether a ceiling's saved class and a request's class
// name the same billing lane, the lane ID being the identity. A request
// carries its lane's class, except a request to an OpenAI-compatible host on
// this computer that states no price, which is local on a metered lane
// (providerconfig.CompatRequestClass). What the host states can change either
// way, so a ceiling saved under one of the two classes keeps applying to the
// lane's requests under the other, each measured by the request's own class.
func SameLaneClass(saved, request string) bool {
	if saved == request {
		return true
	}
	pair := saved + "|" + request
	return pair == BillingClassMeteredAPI+"|"+BillingClassLocal || pair == BillingClassLocal+"|"+BillingClassMeteredAPI
}
