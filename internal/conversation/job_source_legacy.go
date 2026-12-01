package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// Legacy acceptances lack a credential source row ID. The completed attempt
// supplies its exact credential reference and payer without inventing that ID.
func legacyJobSourceDiffers(accepted seam.Accepted, usage seam.UsageAttribution) bool {
	snapshot := accepted.ProviderSnapshot
	return snapshot != nil && (snapshot.CredentialReferenceID != usage.CredentialReferenceID ||
		snapshot.CredentialGeneration != usage.CredentialGeneration || snapshot.Metadata != usage.Metadata)
}

func legacyJobSourceBinding(accepted seam.Accepted, usage seam.UsageAttribution) (seam.WorkBindingIntent, error) {
	selected := accepted.SelectedBinding
	if selected.ModelBindingID == "" || selected.AccountID == "" || selected.RouteInstanceID == "" ||
		selected.RouteTypeID == "" || selected.VendorModelID == "" || !selected.ExecutionMode.Valid() ||
		usage.SelectedBinding == (seam.BindingCoordinate{}) || usage.CredentialReferenceID == "" || usage.CredentialGeneration <= 0 || usage.Metadata.BillingLaneID == "" {
		return seam.WorkBindingIntent{}, admissionConflict("job_source_binding_authority", "The producing binding, credential, or payer evidence is unavailable.")
	}
	if usage.SelectedBinding != selected {
		return seam.WorkBindingIntent{}, admissionConflict("job_source_binding_mismatch", "The producing binding differs from the accepted binding.")
	}
	return seam.WorkBindingIntent{ModelBindingID: selected.ModelBindingID, AccountID: selected.AccountID,
		RouteInstanceID: selected.RouteInstanceID, RouteTypeID: selected.RouteTypeID, VendorModelID: selected.VendorModelID,
		ExecutionMode: selected.ExecutionMode, CredentialReferenceID: usage.CredentialReferenceID,
		BillingLaneID: seam.OpaqueID(usage.Metadata.BillingLaneID)}, nil
}
