package palacescope

import "github.com/jeffpierce/gormlin/internal/seam"

// ResolveWorkspaceBootstrapUnresolved captures workspace inputs without reading
// the profile registry. Callers must resolve and authorize the full role scope
// before reading any database; explicitPersonal is a fallback after profile
// resolution when a profile is present.
func ResolveWorkspaceBootstrapUnresolved(root string, explicit seam.PalaceBootstrapRequest, explicitPersonal string) (WorkspaceBootstrapRoute, error) {
	file, found, err := loadWorkspaceScope(root)
	if err != nil {
		return WorkspaceBootstrapRoute{Status: "workspace_file_invalid"}, err
	}
	profile := file.Profile
	if explicit.Profile != "" {
		profile = explicit.Profile
	}
	var roles seam.PalaceBootstrapScope
	if explicit.Profile == "" {
		roles = file.scope()
	}
	roles = overlay(roles, explicit.Scope)
	if profile == "" && roles.Personal == "" && explicitPersonal != "" {
		roles.Personal = explicitPersonal
	}

	request := seam.PalaceBootstrapRequest{Profile: profile, Scope: nonemptyScope(roles),
		SessionLimit: explicit.SessionLimit, ProjectLimit: explicit.ProjectLimit,
		RecentLimit: explicit.RecentLimit, ContextLimit: explicit.ContextLimit}
	route := WorkspaceBootstrapRoute{Request: request, ResolvedScope: roles,
		PersonalDatabase: roles.Personal, Status: "no_workspace_route"}
	if found {
		route.Status = "workspace_route"
	}
	if explicit.Profile != "" {
		route.Status = "explicit_profile"
	}
	if request.Profile == "" && BootstrapRequestHasRoute(request) {
		route.ScopeResolved = true
	}
	return route, nil
}
