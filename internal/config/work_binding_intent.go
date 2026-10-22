package config

import "github.com/jeffpierce/gormlin/internal/seam"

// WorkBindingIntentFor expands one explicitly selected binding from this exact
// snapshot. Store admission still validates the whole chain in its writer.
func WorkBindingIntentFor(c Config, id seam.OpaqueID) (seam.WorkBindingIntent, error) {
	var out seam.WorkBindingIntent
	if c.Providers == nil {
		return out, workBindingMismatch("normalized_provider_state_missing")
	}
	d := c.Providers.Desired
	b, ok := workBindingByID(d, string(id))
	if !ok {
		return out, workBindingMismatch("binding_absent")
	}
	r, ok := workRouteByID(d, b.RouteID)
	if !ok {
		return out, workBindingMismatch("route_absent")
	}
	credential, ok := workCredentialByID(d, r.CredentialID)
	if !ok {
		return out, workBindingMismatch("credential_reference_absent")
	}
	out = seam.WorkBindingIntent{ModelBindingID: id, AccountID: seam.OpaqueID(r.AccountID), RouteInstanceID: seam.OpaqueID(r.ID), RouteTypeID: seam.OpaqueID(r.TypeID), VendorModelID: b.VendorModelID, ExecutionMode: b.Mode, CredentialReferenceID: seam.CredentialReferenceID(credential.ID), CredentialSourceID: seam.OpaqueID(credential.SourceID), BillingLaneID: seam.OpaqueID(b.BillingLaneID)}
	return out, nil
}
