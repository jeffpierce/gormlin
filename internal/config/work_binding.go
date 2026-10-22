package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateWorkBinding qualifies one explicit desired binding against the
// revision named by the caller. The supplied write transaction is the only
// read authority here: admission must not observe a second revision between
// its revision fence and its binding join.
//
// This is metadata qualification only. It does not resolve credentials,
// authenticate, activate a route, or contact a provider.
func (a *Authority) ValidateWorkBinding(ctx context.Context, tx *ledger.WriteTx, expectedRevision uint64, intent seam.WorkBindingIntent) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.ledger == nil || !tx.BelongsTo(a.ledger) {
		return workBindingMismatch("binding_transaction_owner")
	}
	if err := CheckRevisionTx(ctx, tx, expectedRevision); err != nil {
		return err
	}
	snapshot, err := ReadRevisionTx(ctx, tx, expectedRevision)
	if err != nil {
		return err
	}
	if snapshot.Config.Providers == nil {
		return workBindingMismatch("normalized_provider_state_missing")
	}

	desired := snapshot.Config.Providers.Desired
	binding, ok := workBindingByID(desired, string(intent.ModelBindingID))
	if !ok {
		return workBindingMismatch("binding_absent")
	}
	route, ok := workRouteByID(desired, binding.RouteID)
	if !ok {
		return workBindingMismatch("route_absent")
	}
	account, ok := workAccountByID(desired, route.AccountID)
	if !ok {
		return workBindingMismatch("account_absent")
	}
	vendor, ok := workVendorByID(desired, account.VendorID)
	if !ok {
		return workBindingMismatch("vendor_absent")
	}
	credential, ok := workCredentialByID(desired, route.CredentialID)
	if !ok {
		return workBindingMismatch("credential_reference_absent")
	}
	lane, ok := workLaneByID(desired, binding.BillingLaneID)
	if !ok {
		return workBindingMismatch("billing_lane_absent")
	}
	descriptor, ok := providerconfig.DefaultRegistry().Lookup(route.TypeID)
	if !ok {
		return workBindingMismatch("route_type_absent")
	}

	if !binding.Enabled || !route.Enabled || !account.Enabled || !vendor.Enabled || !credential.Enabled {
		return workBindingMismatch("binding_chain_disabled")
	}
	if binding.ID != string(intent.ModelBindingID) ||
		binding.RouteID != string(intent.RouteInstanceID) ||
		route.TypeID != string(intent.RouteTypeID) ||
		route.AccountID != string(intent.AccountID) ||
		binding.VendorModelID != intent.VendorModelID ||
		binding.Mode != intent.ExecutionMode ||
		binding.BillingLaneID != string(intent.BillingLaneID) ||
		route.CredentialID != string(intent.CredentialReferenceID) ||
		credential.SourceID != string(intent.CredentialSourceID) ||
		credential.AccountID != account.ID ||
		lane.ID != string(intent.BillingLaneID) ||
		!descriptor.Allows(binding.Mode) {
		return workBindingMismatch("binding_coordinate_mismatch")
	}
	if !workHasCredentialGrant(credential, route.ID, binding.Mode, descriptor.CredentialClass) {
		return workBindingMismatch("route_mode_grant_missing")
	}
	return nil
}

func workBindingMismatch(cause string) error {
	return configError(seam.CodeConfigInvalid, cause, "The requested work binding does not match the exact enabled saved provider configuration.")
}

func workBindingByID(desired providerconfig.Desired, id string) (providerconfig.Binding, bool) {
	for _, binding := range desired.Bindings {
		if binding.ID == id {
			return binding, true
		}
	}
	return providerconfig.Binding{}, false
}

func workRouteByID(desired providerconfig.Desired, id string) (providerconfig.Route, bool) {
	for _, route := range desired.Routes {
		if route.ID == id {
			return route, true
		}
	}
	return providerconfig.Route{}, false
}

func workAccountByID(desired providerconfig.Desired, id string) (providerconfig.Account, bool) {
	for _, account := range desired.Accounts {
		if account.ID == id {
			return account, true
		}
	}
	return providerconfig.Account{}, false
}

func workVendorByID(desired providerconfig.Desired, id string) (providerconfig.Vendor, bool) {
	for _, vendor := range desired.Vendors {
		if vendor.ID == id {
			return vendor, true
		}
	}
	return providerconfig.Vendor{}, false
}

func workCredentialByID(desired providerconfig.Desired, id string) (providerconfig.CredentialReference, bool) {
	for _, credential := range desired.Credentials {
		if credential.ID == id {
			return credential, true
		}
	}
	return providerconfig.CredentialReference{}, false
}

func workLaneByID(desired providerconfig.Desired, id string) (providerconfig.BillingLane, bool) {
	for _, lane := range desired.BillingLanes {
		if lane.ID == id {
			return lane, true
		}
	}
	return providerconfig.BillingLane{}, false
}

func workHasCredentialGrant(credential providerconfig.CredentialReference, routeID string, mode seam.ExecutionMode, class string) bool {
	for _, use := range credential.Uses {
		if use.RouteID != routeID || use.ExpectedCredentialClass != class {
			continue
		}
		for _, allowed := range use.Modes {
			if allowed == mode {
				return true
			}
		}
	}
	return false
}
