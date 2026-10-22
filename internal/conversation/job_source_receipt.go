package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// qualifyJobSourceReceipt keeps non-native receipt attribution bound to the
// accepted operation. Native usage has two receipt coordinates: the planned
// transcript source and the accepted receipt for this operation. MarkEffect
// already qualifies an effective resume's source receipt before retaining it.
func qualifyJobSourceReceipt(accepted seam.Accepted, attribution seam.UsageAttribution, view seam.UsageAttemptView) error {
	if attribution.SelectedBinding.ExecutionMode != seam.ExecutionModeNativeAgent {
		if attribution.SourceReceiptID != "" && attribution.SourceReceiptID != accepted.ReceiptID {
			return admissionConflict("job_source_receipt", "The producing usage receipt differs from accepted authority.")
		}
		return nil
	}

	plannedReceipt := attribution.SourceReceiptID
	effective := view.NativeContinuation
	if effective == nil {
		if plannedReceipt != "" {
			return admissionConflict("job_source_native_continuation", "The planned native source receipt has no retained effective continuation evidence.")
		}
		return nil
	}
	if effective.SourceHead != attribution.HeadID || effective.SourceGeneration != attribution.Generation ||
		effective.CredentialSource != attribution.CredentialSource || effective.NativeHome.Validate() != nil ||
		effective.NativeHome.AccountID != attribution.SelectedBinding.AccountID {
		return admissionConflict("job_source_native_continuation", "The retained native continuation differs from the producing usage source.")
	}
	if effective.SourceReceipt != "" && effective.SourceReceipt != plannedReceipt {
		return admissionConflict("job_source_native_receipt", "The effective native source receipt differs from the planned transcript source.")
	}
	switch effective.Mode {
	case seam.ContinuationResume:
		if plannedReceipt == "" || effective.SourceReceipt != plannedReceipt || effective.Session == nil || view.ProviderSession == nil ||
			effective.Session.ProviderSessionID == "" || effective.Session.ProviderSessionID != view.ProviderSession.ProviderSessionID {
			return admissionConflict("job_source_native_resume", "The effective native resume lacks its qualified planned receipt and session.")
		}
	case seam.ContinuationImport:
		// An import may deliberately fall back from a planned resume. It can
		// retain that same transcript receipt or clear it; a different receipt
		// was rejected above.
	case seam.ContinuationEmpty:
		if plannedReceipt != "" || effective.SourceReceipt != "" {
			return admissionConflict("job_source_native_empty", "An empty native continuation cannot cite a source receipt.")
		}
	default:
		return admissionConflict("job_source_native_mode", "The retained native continuation mode is not recognized.")
	}
	return nil
}
