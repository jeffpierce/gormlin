package continuationpolicy

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The classifier owns reuse versus deliberate route-transition import. The
// adapter supplies remote observations; it cannot fall back to a fresh thread.
func Decide(_ context.Context, ev seam.ContinuationEvidence) (seam.ContinuationDecision, *seam.TypedError) {
	managed := !ev.NativeHome.IsZero()
	if failure := validateSelectedHome(ev); failure != nil {
		return seam.ContinuationDecision{}, failure
	}
	if ev.NativeCompactionUnresolved {
		return importDecision(ev, "native_compaction_unresolved_import", sourceIdentity(ev)), nil
	}
	if ev.Remote != nil {
		d, r := ev.Decision, ev.Remote
		if d == nil || r.Failure != "" {
			return importDecision(ev, "remote_observation_unavailable", sourceIdentity(ev)), nil
		}
		if d.NativeHome != ev.NativeHome {
			return importDecision(ev, "native_home_changed_import", sourceIdentity(ev)), nil
		}
		if d.Mode != seam.ContinuationResume || d.Session == nil {
			return importDecision(ev, "resume_unavailable_import", sourceIdentity(ev)), nil
		}
		if !r.Complete || r.ThreadID != d.Session.ProviderSessionID || r.TurnID != d.Session.ProviderTurnID || !continuableRemoteTip(ev) || r.TurnCompletedAt == nil || *r.TurnCompletedAt <= 0 || (r.ThreadStatus != "idle" && r.ThreadStatus != "notLoaded") {
			return importDecision(ev, "remote_tip_mismatch_import", sourceIdentity(ev)), nil
		}
		return *d, nil
	}
	snapshot := ev.History.Continuation
	if snapshot == nil {
		return importDecision(ev, "continuation_snapshot_unavailable_import", sourceIdentity(ev)), nil
	}
	if len(snapshot.Pending) != 0 {
		return importDecision(ev, "prior_attempt_unsettled_import", sourceIdentity(ev)), nil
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
		// The head's lines carry no native session: a stopped turn, another
		// route, or a transcript saved before native session lines existed.
		return importDecision(ev, "head_native_session_missing_import", d.CredentialSource), nil
	}
	d.SourceReceipt = rec.ReceiptID
	if rec.Outcome != seam.OutcomeCompleted && !seam.NativeOverflowContinuation(rec) {
		return importDecision(ev, "head_native_outcome_unqualified_import", d.CredentialSource), nil
	}
	if managed {
		return decideManagedCompleted(ev, d, rec)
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
	d.Mode, d.Reason, d.Session = seam.ContinuationResume, "exact_head_completed_session", rec.ProviderSession
	if seam.NativeOverflowContinuation(rec) {
		d.Reason = "exact_head_overflow_session"
	}
	return d, nil
}

// A failed remote tip is eligible only with the exact committed overflow
// receipt. A generic failed/interrupted turn or an older receipt never suffices.
func continuableRemoteTip(ev seam.ContinuationEvidence) bool {
	var rec *seam.Receipt
	if ev.History.Continuation != nil {
		rec = ev.History.Continuation.Receipt
	}
	if seam.NativeOverflowContinuation(rec) && ev.Decision.NativeContextCheckpointID == "" {
		return ev.Remote.TurnStatus == "failed" && ev.Remote.ThreadStatus == "idle" && rec.ReceiptID == ev.Decision.SourceReceipt &&
			ev.Remote.ThreadID == rec.ProviderSession.ProviderSessionID && ev.Remote.TurnID == rec.ProviderSession.ProviderTurnID
	}
	return ev.Remote.TurnStatus == "completed"
}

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
