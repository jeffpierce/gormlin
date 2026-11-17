package continuationpolicy

import "github.com/jeffpierce/gormlin/internal/seam"

func validateSelectedHome(ev seam.ContinuationEvidence) *seam.TypedError {
	_, captured := ev.Credential.(seam.CodexProtocolCredential)
	if ev.NativeHome.IsZero() {
		if captured {
			return accountIdentityFailure("captured native credential has no accepted home identity")
		}
		return nil
	}
	if !captured || ev.NativeHome.Validate() != nil || ev.NativeHome.AccountID != ev.Binding.AccountID || ev.Binding.RouteTypeID != "RT-OPENAI-SUBSCRIPTION-APPSERVER" || ev.Binding.ExecutionMode != seam.ExecutionModeNativeAgent || ev.Credential.AuthClass() != seam.AuthClassSubscriptionOAuth {
		return accountIdentityFailure("selected native home does not match the selected Codex account")
	}
	return nil
}

// Route replacement can advance its generation without changing the selected
// model or account. Native storage follows the pinned account, not that counter.
func sameNativeSelection(a, b seam.BindingCoordinate) bool {
	return seam.SameNativeSelection(a, b)
}

func sameRouteModelSelection(a, b *seam.RouteModelCoordinate) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return seam.SameNativeRouteModelSelection(a, b)
}

// decideManagedSession continues the recorded thread when it belongs to the
// selected account, home, route and model. The turn that recorded it may have
// completed, failed, been stopped or been interrupted: its outcome is never a
// reason to leave the thread. A sign-in refresh (a new credential generation
// of the same account) keeps the thread; another account does not.
func decideManagedSession(ev seam.ContinuationEvidence, d seam.ContinuationDecision, rec *seam.Receipt) (seam.ContinuationDecision, *seam.TypedError) {
	if !sameNativeSelection(*rec.ActualBinding, ev.Binding) || !sameRouteModelSelection(rec.ActualRouteModel, ev.RouteModel) {
		d.Mode, d.Reason = seam.ContinuationImport, "selected_binding_changed"
		return d, nil
	}
	if rec.NativeHome.Validate() != nil || rec.NativeHome != ev.NativeHome || rec.Continuation == nil || rec.Continuation.NativeHome != rec.NativeHome {
		d.Mode, d.Reason = seam.ContinuationImport, "native_home_changed_import"
		return d, nil
	}
	if rec.CredentialReferenceID == nil || *rec.CredentialReferenceID == "" || *rec.CredentialReferenceID != ev.Credential.ReferenceID() ||
		rec.Continuation.CredentialSource == "" || rec.Continuation.CredentialSource != d.CredentialSource {
		d.Mode, d.Reason = seam.ContinuationImport, "credential_changed_import"
		return d, nil
	}
	if rec.ProviderSession == nil || rec.ProviderSession.ProviderSessionID == "" || rec.ProviderSession.ProviderTurnID == "" {
		d.Mode, d.Reason = seam.ContinuationImport, "provider_session_unavailable_import"
		return d, nil
	}
	session := *rec.ProviderSession
	if session.ProviderGeneration != nil {
		generation := *session.ProviderGeneration
		session.ProviderGeneration = &generation
	}
	d.Mode, d.Reason, d.Session = seam.ContinuationResume, "same_pinned_home_session", &session
	if seam.NativeOverflowContinuation(rec) {
		d.Reason = "same_pinned_home_overflow_session"
	}
	if snapshot := ev.History.Continuation; snapshot != nil && snapshot.NativeContextCheckpoint != nil {
		cp := snapshot.NativeContextCheckpoint
		if cp.ConversationID == ev.History.Conversation.ConversationID && cp.HeadID == ev.History.Conversation.HeadID &&
			cp.Generation == ev.History.Conversation.Generation && cp.SourceReceiptID == rec.ReceiptID &&
			cp.SourceSession.ProviderSessionID == session.ProviderSessionID && cp.Observation.Session.ProviderSessionID == session.ProviderSessionID &&
			cp.Observation.Session.ProviderTurnID != "" && cp.Observation.ItemID != "" && !cp.Observation.ObservedAt.IsZero() {
			compacted := cp.Observation.Session
			d.Session, d.Reason, d.NativeContextCheckpointID = &compacted, "same_pinned_home_compacted_session", cp.ID
		}
	}
	return d, nil
}
