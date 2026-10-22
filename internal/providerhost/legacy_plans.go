package providerhost

import (
	"log/slog"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func legacySourceLocation(cfg config.Config, routeType string) (string, string) {
	switch routeType {
	case providerconfig.RouteTypeAnthropicSubscriptionMessages:
		return credentialsource.AnthropicVendorObserver, cfg.ClaudeCredentialsPath
	case providerconfig.RouteTypeOpenAISubscriptionAppServer:
		if cfg.CodexHome == "" {
			return credentialsource.CodexVendorObserver, ""
		}
		return credentialsource.CodexVendorObserver, filepath.Join(cfg.CodexHome, "auth.json")
	default:
		return "", ""
	}
}

func buildLegacyCommand(snapshot config.Snapshot, options BootstrapOptions, commandID seam.OpaqueID, source string, endpoint *seam.SurfaceEndpoint) (provideractivation.ProviderCommand, error) {
	executable := options.CodexExecutable
	if executable == "" {
		executable = locateCodexExecutable(slog.Default(), string(commandID)).Path
	}
	desired, err := legacyProviderDesired(snapshot, executable)
	if err != nil {
		return provideractivation.ProviderCommand{}, err
	}
	cmd := provideractivation.ProviderCommand{Config: config.ProviderCommand{CommandID: commandID, ExpectedRevision: snapshot.Revision,
		Source: source, Endpoint: endpoint, Desired: desired, RequestLimits: legacyRequestLimits(snapshot)},
		GrantRevisions: map[string]int64{}, RouteGrantRevisions: map[string]map[seam.ExecutionMode]int64{}, Excluded: map[string]providerruntime.RouteUnavailable{}}
	for _, ref := range desired.Credentials {
		plan, intent, err := legacyEnrollmentPlan(snapshot.Config, desired, ref, commandID)
		if err != nil {
			for _, route := range desired.Routes {
				if route.CredentialID == ref.ID {
					cmd.Excluded[route.ID] = provideractivation.UnavailableRoute(route, "credential_metadata", err, commandID, 0)
				}
			}
			continue
		}
		cmd.Credentials = append(cmd.Credentials, plan)
		if intent != nil {
			cmd.SubjectIntents = append(cmd.SubjectIntents, *intent)
		}
		addLegacyGrantRevisions(&cmd, ref)
	}
	return cmd, nil
}

func legacyEnrollmentPlan(cfg config.Config, desired providerconfig.Desired, ref providerconfig.CredentialReference, commandID seam.OpaqueID) (credentialauthority.ActivationPlan, *credentialauthority.SubjectPinIntent, error) {
	routes := map[string]providerconfig.Route{}
	for _, route := range desired.Routes {
		routes[route.ID] = route
	}
	uses := []providerconfig.CredentialUse{}
	for _, use := range ref.Uses {
		route, ok := routes[use.RouteID]
		if !ok || !route.Enabled {
			continue
		}
		for _, mode := range use.Modes {
			one := use
			one.Modes = []seam.ExecutionMode{mode}
			uses = append(uses, one)
		}
	}
	if len(uses) == 0 {
		return credentialauthority.ActivationPlan{}, nil, startupError(seam.CodeCredentialUnavailable, "legacy_reference_inactive", "The legacy source has no active route.")
	}
	first := uses[0]
	route := routes[first.RouteID]
	kind, locator := legacySourceLocation(cfg, route.TypeID)
	if kind == "" || locator == "" || ref.SourceID != legacySourceID(cfg.DataRoot, ref.AccountID, kind) {
		return credentialauthority.ActivationPlan{}, nil, startupError(seam.CodeCredentialUnavailable, "legacy_source_provenance_unavailable", "The legacy source's original location could not be resolved.")
	}
	for _, use := range uses {
		otherKind, otherLocator := legacySourceLocation(cfg, routes[use.RouteID].TypeID)
		if otherKind != kind || otherLocator != locator {
			return credentialauthority.ActivationPlan{}, nil, startupError(seam.CodeCredentialUnavailable, "legacy_source_identity_conflict", "The legacy reference names different source owners.")
		}
	}
	plan := credentialauthority.ActivationPlan{Target: targetFor(route, ref, first),
		Enroll: &credentialauthority.EnrollSourceRequest{CommandID: string(seam.NewOpaqueID()), SourceID: ref.SourceID, AccountID: ref.AccountID,
			Kind: kind, Ownership: credentialauthority.OwnershipVendorObserver, Locator: credentialauthority.Locator{Kind: "file", Path: locator}},
		Register: &credentialauthority.RegisterReferenceRequest{CommandID: string(seam.NewOpaqueID()), ReferenceID: ref.ID, AccountID: ref.AccountID,
			SourceID: ref.SourceID, Enabled: true, Grants: grantsForUses(uses, routes)}}
	return plan, nil, nil
}

func addLegacyGrantRevisions(cmd *provideractivation.ProviderCommand, ref providerconfig.CredentialReference) {
	for _, use := range ref.Uses {
		if cmd.RouteGrantRevisions[use.RouteID] == nil {
			cmd.RouteGrantRevisions[use.RouteID] = map[seam.ExecutionMode]int64{}
		}
		for _, mode := range use.Modes {
			cmd.RouteGrantRevisions[use.RouteID][mode] = 1
		}
	}
}
