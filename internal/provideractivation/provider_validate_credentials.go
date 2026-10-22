package provideractivation

import (
	"strconv"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Extra valid preparations may commit reference metadata when their factory
// route failed. Runtime expectation is a subset; durable graph identity is not.
func comparePrepared(revision uint64, full, runtime providerconfig.Desired, actual []providerruntime.BindingSnapshot, expected map[seam.OpaqueID]expectedProviderBinding, prepared []*credentialauthority.PreparedCredential) error {
	byReference := make(map[seam.CredentialReferenceID]*credentialauthority.PreparedCredential, len(prepared))
	for _, item := range prepared {
		if item == nil {
			return errorString("prepared_credential_missing")
		}
		view, err := item.BindingView()
		if err != nil {
			return errorString("prepared_binding_unavailable")
		}
		identity, err := item.Identity()
		if err != nil {
			return errorString("prepared_identity_unavailable")
		}
		if _, duplicate := byReference[view.CredentialReference]; duplicate {
			return errorString("prepared_reference_duplicate")
		}
		byReference[view.CredentialReference] = item
		if identity.ConfigRevision.String() != strconv.FormatUint(revision, 10) || identity.Target.ReferenceID != string(view.CredentialReference) ||
			identity.Generation != view.CredentialGeneration || identity.PinID != view.PinID || identity.PinRevision != view.PinRevision ||
			identity.AuthClass != view.ExpectedAuthClass || !sameExpiry(identity.ExpiresAt, view.CredentialExpiresAt) {
			return errorString("prepared_identity_mismatch")
		}
		if err := comparePreparedTarget(full, identity, view); err != nil {
			return err
		}
	}
	references, _, err := expectedPreparedRoutes(runtime, expected)
	if err != nil {
		return err
	}
	for reference := range references {
		item, ok := byReference[reference]
		if !ok {
			return errorString("prepared_reference_missing")
		}
		view, err := item.BindingView()
		if err != nil {
			return errorString("prepared_binding_unavailable")
		}
		for _, binding := range actual {
			if binding.CredentialReference != reference {
				continue
			}
			nativeHome, err := deriveNativeHomeForBinding(binding.Binding, view)
			if err != nil || binding.NativeHome != nativeHome {
				return errorString("prepared_native_home_mismatch")
			}
			if binding.ExpectedAuthClass != view.ExpectedAuthClass || binding.CredentialGeneration != view.CredentialGeneration ||
				binding.PinID != view.PinID || binding.PinRevision != view.PinRevision || !sameExpiry(binding.CredentialExpiresAt, view.CredentialExpiresAt) {
				return errorString("prepared_runtime_generation_mismatch")
			}
		}
	}
	return nil
}

func comparePreparedTarget(desired providerconfig.Desired, identity credentialauthority.PreparedCredentialIdentity, view credentialauthority.PreparedBindingView) error {
	target := identity.Target
	credential, ok := desiredCredential(desired, view.CredentialReference)
	route, routeOK := desiredRoute(desired, target.RouteInstanceID)
	if !ok || !routeOK || route.CredentialID != credential.ID ||
		route.AccountID != credential.AccountID || target.AccountID != credential.AccountID || target.SourceID != credential.SourceID ||
		target.ReferenceID != credential.ID || target.RouteTypeID != route.TypeID || view.CredentialReference != seam.CredentialReferenceID(credential.ID) {
		return errorString("prepared_credential_graph_mismatch")
	}
	class, ok := credentialClass(credential, route.ID, target.Mode)
	if !ok || class != target.ExpectedCredentialClass || !providerconfig.RouteAllowsMode(route, target.Mode, desired.Bindings) {
		return errorString("prepared_route_unmatched")
	}
	return nil
}
