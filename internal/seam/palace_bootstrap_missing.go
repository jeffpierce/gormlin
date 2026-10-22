package seam

// WithMissingPalaceBootstrapRoles makes intentionally unconfigured roles
// visible without pretending that an empty database was read successfully.
func WithMissingPalaceBootstrapRoles(response PalaceBootstrapResponse) PalaceBootstrapResponse {
	response.Roles = append([]PalaceBootstrapRoleStatus(nil), response.Roles...)
	roles := []struct{ name, database string }{
		{"personal", response.Scope.Personal}, {"shared", response.Scope.Shared}, {"about", response.Scope.About},
		{"project", response.Scope.Project}, {"sessions", response.Scope.Sessions}, {"handoff", response.Scope.Handoff},
	}
	known := make(map[string]bool, len(response.Roles))
	for _, status := range response.Roles {
		known[status.Role] = true
	}
	for _, role := range roles {
		if role.database == "" && !known[role.name] {
			response.Roles = append(response.Roles, PalaceBootstrapRoleStatus{Role: role.name, Notice: "no configured database for this role"})
			response.Complete = false
		}
	}
	return response
}
