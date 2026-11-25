package config

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateCredentialMutation is the trusted, read-only credential authority
// port. It reads the live configuration; it takes no other state.
// This method does no filesystem, provider, key, or other external work.
func (a *Authority) ValidateCredentialMutation(ctx context.Context, request seam.CredentialConfigValidationRequest) error {
	if a == nil || a.homes == nil {
		return credentialConfigMismatch("credential_authority_unavailable")
	}
	revision, err := strconv.ParseUint(request.ConfigRevision.String(), 10, 63)
	if err != nil || revision == 0 || strconv.FormatUint(revision, 10) != request.ConfigRevision.String() {
		return credentialConfigMismatch("credential_config_revision")
	}
	// The credential is checked against the live settings, whatever revision the
	// request was built on; the identity checks below are what stop a secret
	// being written against the wrong account.
	snapshot, err := a.readCurrent(revision, "credential_mutation:"+request.Action)
	if err != nil {
		return err
	}
	return validateCredentialSnapshot(snapshot, request)
}

// ValidatePreparedCredentialMutation checks the exact candidate before its joined
// publication. When settings moved since preparation, ApplyPreparedProviderCommand
// does not refuse: the delta is re-applied to the live settings (S4-3 ruling;
// provider_command_apply.go, provideractivation provider_delta.go).
func (a *Authority) ValidatePreparedCredentialMutation(p *PreparedProviderCommand, request seam.CredentialConfigValidationRequest) error {
	if p == nil || p.authority != a || p.candidate == nil {
		return credentialConfigMismatch("credential_candidate_owner")
	}
	snapshot := p.Snapshot()
	if request.ConfigRevision.String() != strconv.FormatUint(snapshot.Revision, 10) {
		return credentialConfigMismatch("credential_config_revision")
	}
	return validateCredentialSnapshot(snapshot, request)
}

func validateCredentialSnapshot(snapshot Snapshot, request seam.CredentialConfigValidationRequest) error {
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
				// authority does not read its table.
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

// AcceptsMaterialOwner verifies the joined section belongs to this exact opened
// profile without exposing its settings writer or accepting another profile.
func (a *Authority) AcceptsMaterialOwner(owner interface{ OwnsSettings(*settingsfile.File) bool }) bool {
	return a != nil && a.homes != nil && owner != nil && owner.OwnsSettings(a.homes.Settings)
}
