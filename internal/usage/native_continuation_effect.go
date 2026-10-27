package usage

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateNativeContinuation checks the continuation the adapter actually used
// against the attribution accepted at admission: same head, generation,
// credential source, native home account, and for a resume the same session.
func validateNativeContinuation(accepted seam.UsageAttribution, actual seam.ContinuationDecision, session *seam.ProviderSession) error {
	if actual.Mode != seam.ContinuationEmpty && actual.Mode != seam.ContinuationImport && actual.Mode != seam.ContinuationResume {
		return errors.New("effective native continuation mode is invalid")
	}
	if actual.SourceHead != accepted.HeadID || actual.SourceGeneration != accepted.Generation ||
		actual.CredentialSource != accepted.CredentialSource || actual.NativeHome.Validate() != nil ||
		actual.NativeHome.AccountID != accepted.SelectedBinding.AccountID {
		return errors.New("effective native continuation does not match accepted usage attribution")
	}
	if actual.Mode != seam.ContinuationResume {
		return nil
	}
	if actual.SourceReceipt == "" || actual.SourceReceipt != accepted.SourceReceiptID || actual.Session == nil || session == nil ||
		actual.Session.ProviderSessionID == "" || actual.Session.ProviderSessionID != session.ProviderSessionID {
		return errors.New("effective native resume has no accepted same-source session")
	}
	return nil
}
