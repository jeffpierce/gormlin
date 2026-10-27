package config

import (
	"context"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateCredentialMutation is the trusted, read-only credential authority
// port. It reads the live configuration; the transaction argument is unused.
// This method does no filesystem, provider, key, or other external work.
func (a *Authority) ValidateCredentialMutation(ctx context.Context, _ *ledger.WriteTx, request seam.CredentialConfigValidationRequest) error {
	if a == nil || a.ledger == nil {
		return credentialConfigMismatch("credential_transaction_owner")
	}
	revision, err := strconv.ParseUint(request.ConfigRevision.String(), 10, 63)
	if err != nil || revision == 0 || strconv.FormatUint(revision, 10) != request.ConfigRevision.String() {
		return credentialConfigMismatch("credential_config_revision")
	}
	if err := a.checkRevision(revision); err != nil {
		return err
	}
	snapshot, err := a.revisionSnapshot(revision)
	if err != nil {
		return err
	}
	if snapshot.Config.Providers == nil {
		return credentialConfigMismatch("normalized_provider_state_required")
	}
	desired := snapshot.Config.Providers.Desired
	switch request.Action {
	case "enroll_source", "replace_source":
		if request.SourceID == "" || request.AccountID == "" {
			return credentialConfigMismatch("credential_source_identity")
		}
		found := false
		for _, ref := range desired.Credentials {
			if ref.SourceID != request.SourceID {
				continue
			}
			if ref.AccountID != request.AccountID {
				return credentialConfigMismatch("credential_source_account")
			}
			found = true
		}
		if !found {
			return credentialConfigMismatch("credential_source_absent")
		}
		return nil
	case "retire_source":
		// A removed account's source may be retired only once no reference in
		// the saved graph reads it any more.
		if request.SourceID == "" || request.AccountID == "" {
			return credentialConfigMismatch("credential_source_identity")
		}
		for _, ref := range desired.Credentials {
			if ref.SourceID == request.SourceID {
				return credentialConfigMismatch("credential_source_still_referenced")
			}
		}
		return nil
	case "register_reference", "invalidate":
		for _, ref := range desired.Credentials {
			if ref.ID != request.ReferenceID {
				continue
			}
			if request.Action == "invalidate" {
				if ref.Enabled {
					return credentialConfigMismatch("credential_invalidate_enabled")
				}
				// The credential store owns whether the reference exists; this
				// authority no longer reads its table (join_needs_config.go).
				if ref.AccountID != request.AccountID || ref.SourceID != request.SourceID {
					return credentialConfigMismatch("credential_reference_identity")
				}
				return nil
			}
			if ref.AccountID != request.AccountID || ref.SourceID != request.SourceID || request.Enabled == nil || ref.Enabled != *request.Enabled {
				return credentialConfigMismatch("credential_reference_identity")
			}
			return validateCredentialGrants(desired, ref, request.Grants)
		}
		return credentialConfigMismatch("credential_reference_absent")
	default:
		return credentialConfigMismatch("credential_action_unknown")
	}
}

func validateCredentialGrants(desired providerconfig.Desired, ref providerconfig.CredentialReference, grants []seam.CredentialGrant) error {
	routes := make(map[string]providerconfig.Route, len(desired.Routes))
	for _, route := range desired.Routes {
		routes[route.ID] = route
	}
	expected := make(map[seam.CredentialGrant]bool)
	for _, use := range ref.Uses {
		route, ok := routes[use.RouteID]
		if !ok || route.AccountID != ref.AccountID || route.CredentialID != ref.ID {
			return credentialConfigMismatch("credential_grant_route")
		}
		for _, mode := range use.Modes {
			expected[seam.CredentialGrant{RouteInstanceID: route.ID, RouteTypeID: route.TypeID, Mode: mode, ExpectedCredentialClass: use.ExpectedCredentialClass}] = true
		}
	}
	if len(expected) != len(grants) {
		return credentialConfigMismatch("credential_grants_differ")
	}
	for _, grant := range grants {
		if !expected[grant] {
			return credentialConfigMismatch("credential_grants_differ")
		}
		delete(expected, grant)
	}
	if len(expected) != 0 {
		return credentialConfigMismatch("credential_grants_differ")
	}
	return nil
}

func credentialConfigMismatch(cause string) error {
	return configError(seam.CodeConfigInvalid, cause, "The credential mutation does not match the exact saved provider configuration.")
}
