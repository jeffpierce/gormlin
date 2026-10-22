package contextbudget

// LimitWindow applies a configured agent budget without relabeling it as a
// provider fact. A positive hint can reduce a known provider window; when the
// provider window is unknown it supplies only the explicitly configured budget.
func LimitWindow(providerWindow int64, configured *int64) int64 {
	if configured == nil || *configured <= 0 {
		return providerWindow
	}
	if providerWindow <= 0 || *configured < providerWindow {
		return *configured
	}
	return providerWindow
}
