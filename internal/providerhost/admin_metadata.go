package providerhost

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Build read targets by route, preserving all desired rows in projection. This
// never compiles or normalizes a whole graph merely to answer a diagnostic read.
func (r *AdminReader) observeTopologyMetadata(ctx context.Context, state config.ProviderState) (map[string]credentialauthority.ResolveTarget, map[string]credentialauthority.ActivationMetadata, []providerruntime.RouteUnavailable) {
	targets := []credentialauthority.ResolveTarget{}
	bindingTargets := map[string]credentialauthority.ResolveTarget{}
	metadata := map[string]credentialauthority.ActivationMetadata{}
	failed := map[string]providerruntime.RouteUnavailable{}
	d := state.Desired
	for _, route := range d.Routes {
		if ctx.Err() != nil {
			break
		}
		if !route.Enabled {
			continue
		}
		failure := adminRouteTargetError(d, route)
		if failure != nil {
			failed[route.ID] = adminRouteFailure(route, state, "route_policy", failure)
			continue
		}
		ref, _ := adminCredential(d, route.CredentialID)
		_, modes, _ := providerconfig.EffectiveRoutePolicy(route, d.Bindings)
		for _, mode := range modes {
			use, ok := credentialUse(ref.Uses, route.ID, mode)
			if !ok {
				failed[route.ID] = adminRouteFailure(route, state, "credential_metadata", adminError(seam.CodeCredentialWrongLane, "credential_grant_missing"))
				continue
			}
			target := targetFor(route, ref, use)
			targets = append(targets, target)
			for _, binding := range d.Bindings {
				if binding.RouteID == route.ID && binding.Mode == mode {
					bindingTargets[binding.ID] = target
				}
			}
		}
	}
	if r.resources == nil || r.resources.Credentials == nil {
		for _, target := range targets {
			for _, route := range d.Routes {
				if route.ID == target.RouteInstanceID {
					failed[route.ID] = adminRouteFailure(route, state, "credential_metadata", adminError(seam.CodeCredentialUnavailable, "credential_metadata_unavailable"))
				}
			}
		}
	} else {
		for _, result := range r.resources.Credentials.ReadActivationMetadataEach(ctx, targets) {
			if result.Err == nil {
				metadata[metadataKey(result.Metadata.Target)] = result.Metadata
				continue
			}
			for _, route := range d.Routes {
				if route.ID == result.Target.RouteInstanceID {
					failed[route.ID] = adminRouteFailure(route, state, "credential_metadata", result.Err)
				}
			}
		}
	}
	failures := make([]providerruntime.RouteUnavailable, 0, len(failed))
	for _, failure := range failed {
		failures = append(failures, failure)
	}
	return bindingTargets, metadata, failures
}

func adminRouteFailure(route providerconfig.Route, state config.ProviderState, stage string, err error) providerruntime.RouteUnavailable {
	return provideractivation.UnavailableRoute(route, stage, err, "", state.RouteGenerations[route.ID])
}
func hasRuntimeFailure(d providerruntime.Diagnostics, f providerruntime.RouteUnavailable) bool {
	for _, row := range d.Unavailable {
		if row.RouteInstanceID == f.RouteInstanceID && row.AccountID == f.AccountID && row.RouteTypeID == f.RouteTypeID {
			return true
		}
	}
	return false
}
func adminCredential(d providerconfig.Desired, id string) (providerconfig.CredentialReference, bool) {
	for _, ref := range d.Credentials {
		if ref.ID == id {
			return ref, true
		}
	}
	return providerconfig.CredentialReference{}, false
}
func adminRouteTargetError(d providerconfig.Desired, route providerconfig.Route) error {
	if adminOwnerAmbiguous(d, route) {
		return adminError(seam.CodeConfigInvalid, "route_owner_identity_ambiguous")
	}
	accountFound, vendorFound := false, false
	var account providerconfig.Account
	for _, item := range d.Accounts {
		if item.ID == route.AccountID {
			account = item
			accountFound = true
			break
		}
	}
	for _, vendor := range d.Vendors {
		if vendor.ID == account.VendorID {
			vendorFound = true
			break
		}
	}
	if !accountFound || !vendorFound {
		return adminError(seam.CodeConfigInvalid, "route_account_identity_unavailable")
	}
	ref, found := adminCredential(d, route.CredentialID)
	if !found {
		return adminError(seam.CodeCredentialUnavailable, "credential_reference_missing")
	}
	if ref.AccountID != route.AccountID {
		return adminError(seam.CodeCredentialWrongLane, "credential_account_mismatch")
	}
	if !ref.Enabled {
		return adminError(seam.CodeCredentialUnavailable, "credential_reference_disabled")
	}
	if err := providerconfig.RoutePreparationError(route, providerconfig.DefaultRegistry()); err != nil {
		return err
	}
	lane, modes, err := providerconfig.EffectiveRoutePolicy(route, d.Bindings)
	if err != nil {
		return adminError(seam.CodeConfigInvalid, "route_payer_or_mode_unresolved")
	}
	descriptor, _ := providerconfig.DefaultRegistry().Lookup(route.TypeID)
	if descriptor.VendorID != account.VendorID {
		return adminError(seam.CodeCredentialWrongLane, "route_vendor_identity_mismatch")
	}
	laneFound := false
	for _, item := range d.BillingLanes {
		if item.ID == lane {
			laneFound = true
			if item.IntendedClass != descriptor.IntendedBillingClass {
				return adminError(seam.CodeCredentialWrongLane, "route_payer_class_mismatch")
			}
		}
	}
	if !laneFound {
		return adminError(seam.CodeConfigInvalid, "route_payer_identity_unavailable")
	}
	for _, mode := range modes {
		if !mode.Valid() || !descriptor.Allows(mode) {
			return adminError(seam.CodeConfigInvalid, "route_execution_mode_unavailable")
		}
		use, ok := credentialUse(ref.Uses, route.ID, mode)
		if !ok || use.ExpectedCredentialClass != descriptor.CredentialClass {
			return adminError(seam.CodeCredentialWrongLane, "credential_grant_class_mismatch")
		}
	}
	return nil
}

func adminOwnerAmbiguous(d providerconfig.Desired, route providerconfig.Route) bool {
	routes, accounts, refs, vendors, lanes := 0, 0, 0, 0, 0
	vendorID := ""
	for _, item := range d.Routes {
		if item.ID == route.ID {
			routes++
		}
	}
	for _, item := range d.Accounts {
		if item.ID == route.AccountID {
			accounts++
			vendorID = item.VendorID
		}
	}
	for _, item := range d.Credentials {
		if item.ID == route.CredentialID {
			refs++
		}
	}
	for _, item := range d.Vendors {
		if item.ID == vendorID {
			vendors++
		}
	}
	lane, _, _ := providerconfig.EffectiveRoutePolicy(route, d.Bindings)
	for _, item := range d.BillingLanes {
		if item.ID == lane {
			lanes++
		}
	}
	return routes > 1 || accounts > 1 || refs > 1 || vendors > 1 || lanes > 1
}

type adminFailure struct {
	typed    seam.TypedError
	original error
}

func (e *adminFailure) Error() string   { return e.typed.Error() }
func (e *adminFailure) Unwrap() []error { return []error{e.typed, e.original} }
func adminReadFailure(err error, fallback string) error {
	cause := startupCause(err)
	if cause == "startup_operation_failed" {
		cause = fallback
	}
	code := seam.CodeRouteUnavailable
	var typed seam.TypedError
	if errors.As(err, &typed) {
		code = typed.Code
	}
	safe := adminError(code, cause).(seam.TypedError)
	return &adminFailure{safe, err}
}
