package seam

// SameNativeSelection compares the semantic account, route, model and mode
// selected for native continuation. Inventory generation may advance while
// those identities and the pinned native home remain unchanged.
func SameNativeSelection(a, b BindingCoordinate) bool {
	a.RouteGeneration, b.RouteGeneration = 0, 0
	return a == b
}

// SameNativeThreadOwner answers whether a native thread recorded under a
// belongs to selection b: the same account, route and mode. The model is not
// part of it: Codex takes the model on every turn/start ("Override the model
// for this turn and subsequent turns"), as its own /model does, so a model
// change continues the thread instead of starting a new one.
func SameNativeThreadOwner(a, b BindingCoordinate) bool {
	return a.AccountID == b.AccountID && a.RouteInstanceID == b.RouteInstanceID &&
		a.RouteTypeID == b.RouteTypeID && a.ExecutionMode == b.ExecutionMode
}

func SameNativeRouteModelSelection(a, b *RouteModelCoordinate) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return SameNativeSelection(a.BindingProjection(), b.BindingProjection())
}
