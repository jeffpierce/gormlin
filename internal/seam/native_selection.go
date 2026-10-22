package seam

// SameNativeSelection compares the semantic account, route, model and mode
// selected for native continuation. Inventory generation may advance while
// those identities and the pinned native home remain unchanged.
func SameNativeSelection(a, b BindingCoordinate) bool {
	a.RouteGeneration, b.RouteGeneration = 0, 0
	return a == b
}

func SameNativeRouteModelSelection(a, b *RouteModelCoordinate) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return SameNativeSelection(a.BindingProjection(), b.BindingProjection())
}
