package message

import "github.com/jeffpierce/gormlin/internal/seam"

func estimateTarget(target seam.ContextWindowTarget) (seam.ExecutionMode, seam.BindingCoordinate, bool) {
	if target.ConversationID == "" || (target.Binding == nil) == (target.RouteModel == nil) {
		return "", seam.BindingCoordinate{}, false
	}
	var binding seam.BindingCoordinate
	if target.Binding != nil {
		binding = *target.Binding
	} else {
		r := target.RouteModel
		if r.IsPool() {
			return "", binding, false
		}
		binding = (seam.RouteModelCoordinate{RouteModelIntent: *r}).BindingProjection()
	}
	return binding.ExecutionMode, binding, binding.ExecutionMode.Valid() && binding.VendorModelID != "" && binding.AccountID != ""
}

func estimateCoordinateMatches(t seam.Transcript, coordinate seam.ConversationCoordinate) bool {
	c := t.Conversation
	return c.ConversationID == coordinate.ConversationID && c.HeadID == coordinate.HeadID &&
		c.Generation == coordinate.Generation && c.StandingAgentID == coordinate.StandingAgentID
}

// Check all work on this conversation, not merely the selected model: an
// operation on another route can still change the history being projected.
func (a *Authority) contextEstimateActive(conversationID seam.OpaqueID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, op := range a.inFlight {
		if op != nil && !op.terminal && op.conversationID == conversationID {
			return true
		}
	}
	return false
}

func nativeContextRetained(t seam.Transcript) bool {
	c := t.Continuation
	if c == nil {
		return false
	}
	if len(c.Pending) > 0 || c.NativeContextCheckpoint != nil {
		return true
	}
	if c.Receipt == nil {
		return false
	}
	r := c.Receipt
	return r.ProviderSession != nil && r.ProviderSession.ProviderSessionID != "" &&
		((r.ActualBinding != nil && r.ActualBinding.ExecutionMode == seam.ExecutionModeNativeAgent) ||
			(r.ActualRouteModel != nil && r.ActualRouteModel.ExecutionMode == seam.ExecutionModeNativeAgent))
}
