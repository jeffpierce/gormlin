package config

import "github.com/jeffpierce/gormlin/internal/seam"

type pagePermissionSnapshot struct {
	rules    []seam.PagePermissionRule
	revision uint64
}

// Called at every authority publication, under mu (or before construction
// escapes). This immutable view belongs to that SAME owner/publication.
func (a *Authority) publishPagePermissionsLocked() {
	a.pagePermissionSnapshot.Store(&pagePermissionSnapshot{clonePagePermissions(a.config.PagePermissions), a.revision})
}

// PagePermissionSnapshot is lock-free with respect to every config writer.
// It never projects consumers, dispatches work, or waits behind their IO.
func (a *Authority) PagePermissionSnapshot() ([]seam.PagePermissionRule, uint64) {
	p := a.pagePermissionSnapshot.Load()
	if p == nil {
		return nil, 0
	}
	return clonePagePermissions(p.rules), p.revision
}
