package continuationpolicy

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The classifier owns reuse versus import. The next native turn continues the
// conversation's most recent thread for the same account, home and route
// whatever the previous turn's outcome; it imports only when no thread was
// ever recorded for this selection, the selection changed since that thread,
// Codex refused the resume, or the person chose a fresh context.
func Decide(_ context.Context, ev seam.ContinuationEvidence) (seam.ContinuationDecision, *seam.TypedError) {
	managed := !ev.NativeHome.IsZero()
	if failure := validateSelectedHome(ev); failure != nil {
		return seam.ContinuationDecision{}, failure
	}
	if ev.NativeCompactionUnresolved {
		return importDecision(ev, "native_compaction_unresolved_import", sourceIdentity(ev)), nil
	}
	if ev.Remote != nil {
		return decideRemote(ev), nil
	}
	snapshot := ev.History.Continuation
	if snapshot == nil {
		return importDecision(ev, "continuation_snapshot_unavailable_import", sourceIdentity(ev)), nil
	}
	source, ok := ev.Credential.(seam.CredentialSource)
	if !ok || source.SourceIdentity() == "" {
		return seam.ContinuationDecision{}, accountIdentityFailure("selected Codex profile has no stable account identity")
	}
	d := seam.ContinuationDecision{NativeHome: ev.NativeHome, Mode: seam.ContinuationEmpty, Reason: "empty_committed_history", SourceHead: ev.History.Conversation.HeadID, SourceGeneration: ev.History.Conversation.Generation, CredentialSource: source.SourceIdentity()}
	if abandoned := snapshot.NativeAbandon; abandoned != nil && sameNativeSelection(abandoned.Authority.Binding, ev.Binding) && sameRouteModelSelection(abandoned.Authority.RouteModel, ev.RouteModel) {
		if failure := validateNativeAbandon(ev, abandoned, d.CredentialSource); failure != nil {
			return seam.ContinuationDecision{}, failure
		}
		d.Mode, d.Reason = seam.ContinuationImport, "native_local_abandon_fresh_context"
		d.NativeAbandonReceiptID = abandoned.ReceiptID
		if len(ev.History.Entries) == 0 {
			d.Mode = seam.ContinuationEmpty
		}
		return d, nil
	}
	if ev.NativeCatalogRefresh != nil {
		return decideCatalogRefresh(ev, d, snapshot)
	}
	if grant := snapshot.Recovery; grant != nil && ((managed && sameNativeSelection(grant.Binding, ev.Binding)) || (!managed && grant.Binding == ev.Binding)) {
		if managed {
			if grant.NativeHome.Validate() != nil || grant.NativeHome != ev.NativeHome || grant.CredentialSource == "" || grant.HeadID != ev.History.Conversation.HeadID || grant.Generation != ev.History.Conversation.Generation {
				// A stale optional grant never blocks a fresh import from the
				// committed host transcript.
			} else {
				d.Mode, d.Reason, d.RecoveryEventID = seam.ContinuationImport, "operator_continued_saved_conversation", grant.EventID
				if len(ev.History.Entries) == 0 {
					d.Mode = seam.ContinuationEmpty
				}
				return d, nil
			}
		} else if grant.NativeHome.IsZero() && grant.CredentialSource == d.CredentialSource {
			d.Mode, d.Reason, d.RecoveryEventID = seam.ContinuationImport, "operator_continued_saved_conversation", grant.EventID
			if len(ev.History.Entries) == 0 {
				d.Mode = seam.ContinuationEmpty
			}
			return d, nil
		}
	}
	if len(ev.History.Entries) == 0 {
		return d, nil
	}
	rec := snapshot.Receipt
	if rec == nil || rec.ActualBinding == nil {
		// No line of this conversation, on its head or before it, names a
		// started native turn: no thread was ever recorded to continue.
		return importDecision(ev, "no_native_thread_recorded_import", d.CredentialSource), nil
	}
	if reason := laterTurnsLeaveThread(ev, snapshot.ThreadSource); reason != "" {
		return importDecision(ev, reason, d.CredentialSource), nil
	}
	d.SourceReceipt = rec.ReceiptID
	if managed {
		return decideManagedSession(ev, d, rec)
	}
	if *rec.ActualBinding != ev.Binding {
		d.Mode, d.Reason = seam.ContinuationImport, "selected_binding_changed"
		return d, nil
	}
	if !rec.NativeHome.IsZero() || (rec.Continuation != nil && !rec.Continuation.NativeHome.IsZero()) {
		d.Mode, d.Reason = seam.ContinuationImport, "managed_history_import"
		return d, nil
	}
	if rec.Continuation == nil || rec.Continuation.CredentialSource != d.CredentialSource || rec.CredentialReferenceID == nil || *rec.CredentialReferenceID != ev.Credential.ReferenceID() || rec.CredentialGeneration == nil || *rec.CredentialGeneration != ev.Credential.Generation() {
		d.Mode, d.Reason = seam.ContinuationImport, "credential_changed_import"
		return d, nil
	}
	if rec.ProviderSession == nil || rec.ProviderSession.ProviderSessionID == "" || rec.ProviderSession.ProviderTurnID == "" {
		d.Mode, d.Reason = seam.ContinuationImport, "provider_session_unavailable_import"
		return d, nil
	}
	d.Mode, d.Reason, d.Session = seam.ContinuationResume, "exact_selection_session", rec.ProviderSession
	if seam.NativeOverflowContinuation(rec) {
		d.Reason = "exact_head_overflow_session"
	}
	return d, nil
}

// decideRemote qualifies a resume against what Codex reported for the thread.
// The thread's latest turn may be completed, interrupted, failed or still
// settling: Codex continues its own thread from any of them, so the tip never
// turns a resume into an import. Only Codex refusing the resume, or answering
// for another thread, does.
func decideRemote(ev seam.ContinuationEvidence) seam.ContinuationDecision {
	d, r := ev.Decision, ev.Remote
	if d == nil {
		return importDecision(ev, "remote_observation_unavailable", sourceIdentity(ev))
	}
	if d.NativeHome != ev.NativeHome {
		return importDecision(ev, "native_home_changed_import", sourceIdentity(ev))
	}
	if d.Mode != seam.ContinuationResume || d.Session == nil {
		return importDecision(ev, "resume_unavailable_import", sourceIdentity(ev))
	}
	switch r.Failure {
	case RemoteResumeRefused, RemoteResumeIdentityChanged:
		return importDecision(ev, "codex_refused_resume_import", sourceIdentity(ev))
	}
	if r.Failure == "" && r.ThreadID != "" && r.ThreadID != d.Session.ProviderSessionID {
		return importDecision(ev, "codex_answered_other_thread_import", sourceIdentity(ev))
	}
	return *d
}

// Remote failures the adapter reports when Codex itself refused the resume.
const (
	RemoteResumeRefused         = "thread_resume_failed"
	RemoteResumeIdentityChanged = "resume_thread_identity_changed"
)

func sourceIdentity(ev seam.ContinuationEvidence) string {
	if source, ok := ev.Credential.(seam.CredentialSource); ok {
		return source.SourceIdentity()
	}
	return ""
}

func importDecision(ev seam.ContinuationEvidence, reason, source string) seam.ContinuationDecision {
	mode := seam.ContinuationImport
	if len(ev.History.Entries) == 0 {
		mode = seam.ContinuationEmpty
	}
	return seam.ContinuationDecision{NativeHome: ev.NativeHome, Mode: mode, Reason: reason,
		SourceHead: ev.History.Conversation.HeadID, SourceGeneration: ev.History.Conversation.Generation,
		CredentialSource: source}
}

func accountIdentityFailure(message string) *seam.TypedError {
	return &seam.TypedError{Code: seam.CodeCredentialUnavailable, Phase: seam.PhaseCredential,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionManual, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "continuationpolicy", Type: "stable_account_identity_unavailable"}}
}

func Failure(reason string) *seam.TypedError {
	return &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseProvider,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationOperatorAttention,
		Message: reason, UnderlyingCause: seam.UnderlyingCause{Source: "cmd/gormlin.hostClassifier", Type: "continuation_unreconciled", Message: reason}}
}
