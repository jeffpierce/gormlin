package message

import "github.com/jeffpierce/gormlin/internal/seam"

// A queued legacy job result retains the credential reference of its original
// selection. Credential generations may refresh, but a different reference is
// not the same selection. A current explicit conversation choice clears this.
func expectedJobCredentialFailure(expected seam.CredentialReferenceID, provider providerSnapshot) *seam.TypedError {
	if expected == "" {
		return nil
	}
	if provider.credential != nil && provider.credential.ReferenceID() == expected {
		return nil
	}
	return &seam.TypedError{Code: seam.CodeCredentialUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
		Message:         "The saved job result's provider credential is unavailable or has changed. Choose the current conversation model to continue.",
		UnderlyingCause: seam.UnderlyingCause{Source: "message.inbox", Type: "job_result_credential_changed"}}
}
