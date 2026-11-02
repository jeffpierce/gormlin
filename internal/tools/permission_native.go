package tools

// PermissionAuthority returns the installed authority, nil when none is.
func (r *Registry) PermissionAuthority() PermissionAuthority {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.permission
}

// PermissionPreview renders arguments for an Ask card the way tool calls do.
func PermissionPreview(tool string, args map[string]any) string { return callPreview(tool, args) }

// PermissionPathScopes turns paths into rule scopes, resolved the way tool
// calls are. Paths that cannot be resolved are dropped.
func PermissionPathScopes(paths, roots []string) []string {
	var scopes []string
	for _, raw := range paths {
		if path := scopePath(raw, roots); path != "" {
			scopes = append(scopes, "path:"+path)
		}
	}
	return scopes
}
