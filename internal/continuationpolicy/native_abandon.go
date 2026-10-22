package continuationpolicy

import "github.com/jeffpierce/gormlin/internal/seam"

// validateNativeAbandon binds a fresh normal credential admission to the
// immutable local-abandon receipt. It deliberately does not restore the old
// provider session or inspect the remote native service.
func validateNativeAbandon(ev seam.ContinuationEvidence, abandoned *seam.NativeAbandonContext, source string) *seam.TypedError {
	if ev.NativeHome.IsZero() || abandoned.ConversationID != ev.History.Conversation.ConversationID || abandoned.HeadID != ev.History.Conversation.HeadID || abandoned.Generation != ev.History.Conversation.Generation {
		return Failure("native local-abandon context no longer matches the committed head")
	}
	if abandoned.OperationID == "" || abandoned.ReceiptID == "" || abandoned.Authority.OperationID != abandoned.OperationID || abandoned.Authority.NativeHome.Validate() != nil || abandoned.Authority.NativeHome != ev.NativeHome || !sameNativeSelection(abandoned.Authority.Binding, ev.Binding) || !sameRouteModelSelection(abandoned.Authority.RouteModel, ev.RouteModel) {
		return Failure("native local-abandon authority no longer matches the selected home")
	}
	if abandoned.CredentialSource == "" || abandoned.CredentialSource != source || abandoned.Authority.CredentialReferenceID == "" || abandoned.Authority.CredentialReferenceID != ev.Credential.ReferenceID() || abandoned.Authority.CredentialGeneration <= 0 || ev.Credential.Generation() <= 0 {
		return Failure("native local-abandon requires a freshly admitted matching credential")
	}
	return nil
}
