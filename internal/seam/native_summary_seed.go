package seam

// CauseNativeSummarySeedRequired names a native dispatch that learned, before
// any provider turn started, that it must open a new provider thread for a
// conversation that has history (for example Codex refused to resume the
// earlier thread). A new thread starts from Gormlin's summary of the
// conversation, never the saved transcript, so the message authority prepares
// the request again (which writes that summary) and dispatches it once more.
const CauseNativeSummarySeedRequired = "native_thread_summary_seed_required"

// NativeSummarySeedFailure is that answer; reason is the continuation reason
// that moved the turn to a new thread.
func NativeSummarySeedFailure(reason string) *TypedError {
	return &TypedError{Code: CodeProtocolUnqualified, Phase: PhaseProvider,
		Retryability: RetryExplicitPolicyOnly, Fallback: FallbackNever, Resumption: ResumptionManual,
		Presentation: PresentationOperatorAttention,
		Message:      "The native thread could not be continued and the new one needs Gormlin's summary of the conversation first.",
		UnderlyingCause: UnderlyingCause{Source: "provider.native.continuation", Type: CauseNativeSummarySeedRequired,
			Reason: reason}}
}

// NativeSummarySeedRequired reports whether failure is that answer.
func NativeSummarySeedRequired(failure *TypedError) bool {
	return failure != nil && failure.UnderlyingCause.Type == CauseNativeSummarySeedRequired
}

// NeedsNativeSummarySeed reports whether a request that is about to open a new
// native thread must first be prepared with Gormlin's summary: the
// conversation has history and the request carries no summary yet.
func NeedsNativeSummarySeed(req DispatchRequest) bool {
	return len(req.History.Entries) > 0 && req.ContextSummary == ""
}
