package seam

// NativeOverflowContinuation qualifies the one failed native turn that can
// continue its exact thread: Codex has marked that thread full so its next turn
// performs provider-owned compaction. It never authorizes replay of the turn.
func NativeOverflowContinuation(rec *Receipt) bool {
	if rec == nil || rec.Outcome != OutcomeFailed || rec.ActualBinding == nil ||
		rec.ActualBinding.RouteTypeID != "RT-OPENAI-SUBSCRIPTION-APPSERVER" ||
		rec.ActualBinding.ExecutionMode != ExecutionModeNativeAgent || rec.Error == nil ||
		rec.Error.UnderlyingCause.ProviderStatus != "turn/completed:failed" ||
		rec.ProviderSession == nil || rec.ProviderSession.ProviderSessionID == "" || rec.ProviderSession.ProviderTurnID == "" {
		return false
	}
	overflow, ok := ContextOverflowOf(rec.Error, nil)
	return ok && overflow.Provider == "codex" && overflow.ProviderCode == "contextWindowExceeded"
}
