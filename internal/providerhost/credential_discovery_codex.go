package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// codexRow resolves the current route locator on each read. A missing selected
// installation remains missing; it never silently jumps to a different route.
func (d *CredentialDiscoverer) codexRow(ctx context.Context, operationID string) seam.DiscoveredCredentialSource {
	row := seam.DiscoveredCredentialSource{SourceID: "native:codex:executable",
		Provider: seam.CredentialSourceProviderCodex, Kind: seam.CredentialSourceKindCodexExecutable,
		Label: "Codex CLI", State: seam.CredentialSourceNotChecked,
		CauseType: seam.CredentialCauseObservationUnavailable}
	selection, routeID, selected, err := configuredCodexInstallation(ctx, d.authority)
	provenance := seam.ProvenanceConfiguredRoute
	if err != nil {
		d.log.Debug("codex installation selection unavailable", "module", "providerhost",
			"operation_id", operationID, "cause_type", "configuration_unavailable")
		return row
	}
	if selected {
		d.log.Debug("codex discovery installation selected", "module", "providerhost",
			"operation_id", operationID, "route_id", routeID,
			"installation_kind", selection.Kind, "installation_path", selection.Path)
	} else {
		if d.authority == nil {
			var ok bool
			selection, _, ok, err = selectedCodexInstallation(ctx, nil, d.resources)
			if err != nil {
				return row
			}
			if ok {
				d.log.Debug("codex discovery legacy locator selected", "module", "providerhost",
					"operation_id", operationID, "installation_kind", selection.Kind,
					"installation_path", selection.Path)
			} else {
				selection = providerconfig.NativeInstallation{}
			}
		}
		if selection.Kind == "" {
			search := locateCodexExecutable(d.log, operationID)
			if search.Path == "" {
				if search.Completed {
					row.State, row.CauseType = seam.CredentialSourceAbsent, ""
				}
				return row
			}
			selection = search.Installation
			if selection.Kind == "" {
				selection = providerconfig.CodexInstallationForPath(search.Path)
			}
			provenance = seam.ProvenanceKnownLocation
		}
	}
	resolved := resolveCodexInstallation(selection, d.log, operationID)
	if resolved.Path != "" {
		row.State, row.CauseType = seam.CredentialSourceFound, ""
		row.Endpoint, row.InstallationPath, row.Provenance = resolved.Path, resolved.Installation.Path, provenance
	} else if resolved.Completed {
		row.State, row.CauseType = seam.CredentialSourceAbsent, ""
	}
	return row
}
