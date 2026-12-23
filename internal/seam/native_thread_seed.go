package seam

// CauseNativeThreadSeedRequired names a native dispatch that learned, before
// any provider turn started, that it must open a new provider thread for a
// conversation that has history (for example Codex refused to resume the
// earlier thread). The message authority then prepares the new thread's
// starting context (NativeThreadSeedPrepared) and dispatches once more.
const CauseNativeThreadSeedRequired = "native_thread_seed_required"

// NativeThreadSeedFailure is that answer; reason is the continuation reason
// that moved the turn to a new thread.
func NativeThreadSeedFailure(reason string) *TypedError {
	return &TypedError{Code: CodeProtocolUnqualified, Phase: PhaseProvider,
		Retryability: RetryExplicitPolicyOnly, Fallback: FallbackNever, Resumption: ResumptionManual,
		Presentation: PresentationOperatorAttention,
		Message:      "The native thread could not be continued and the new one needs Gormlin's prepared starting context first.",
		UnderlyingCause: UnderlyingCause{Source: "provider.native.continuation", Type: CauseNativeThreadSeedRequired,
			Reason: reason}}
}

// NativeThreadSeedRequired reports whether failure is that answer.
func NativeThreadSeedRequired(failure *TypedError) bool {
	return failure != nil && failure.UnderlyingCause.Type == CauseNativeThreadSeedRequired
}

// NeedsNativeThreadSeed reports whether a request that is about to open a new
// native thread must first go back to the message authority: the
// conversation has history and nobody has prepared the thread's starting
// context yet. A prepared request carries the saved summary (if any) and the
// committed rows it does not cover, and the native adapter sends exactly that.
func NeedsNativeThreadSeed(req DispatchRequest) bool {
	return len(req.History.Entries) > 0 && !req.NativeThreadSeedPrepared
}

// NativeSeedHistory is the saved rows as a new native thread receives them,
// and how many goal blocks were left out. The native route sends the current
// goal in its own host instructions, so an earlier turn's goal block would be
// a second, possibly ended, active goal. Every other host append stays.
func (t Transcript) NativeSeedHistory() (Transcript, int) {
	omitted := 0
	t.Entries = append([]TranscriptEntry(nil), t.Entries...)
	for i := range t.Entries {
		var kept []HostPromptAppend
		for _, addition := range t.Entries[i].HostPromptAppends {
			if addition.GoalPrompt {
				omitted++
				continue
			}
			kept = append(kept, addition)
		}
		t.Entries[i].HostPromptAppends = kept
	}
	return t.WithRetainedSentKeyframes(), omitted
}
