// Gormlin-native; nothing ported.
//
// runtime_families.go mounts a face's families, at bind and on a live edit. An
// edit that changes only which families a face serves is applied in place: the
// running server swaps its registry (Server.SetFamilies) and reconciles its
// advertised tools, so the address stays, connected clients stay connected, and
// a client holding a listen stream is told the list changed. Every other edit
// that shapes the listener still rebinds (runtime_apply.go).
package toolface

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// mountFamiliesLocked builds the registry for face's families and records
// which mounted and which did not. A family that could not be mounted is
// reported, never silently skipped: a face serving fewer families than its
// configuration names is a fact the operator has to be able to see.
func (r *Runtime) mountFamiliesLocked(face seam.FaceConfig) (*tools.Registry, []string) {
	registry, mounted, unavailable := MountFamilies(face.Families, r.cfg.Deps)
	r.state.Families = mounted
	r.famUnavailable = unavailable
	if len(unavailable) > 0 {
		r.faceLog().Warn("tool face family unavailable", "effect", "family_tools_not_served", "receipt", true,
			"unavailable", unavailable, "mounted", mounted)
	}
	if r.cfg.Permissions != nil {
		registry.SetPermissions(r.cfg.Permissions, r.cfg.Permissions.Risk)
	}
	return registry, mounted
}

// familiesOnlyEdit reports whether face differs from reference in nothing that
// shapes the listener except its families.
func familiesOnlyEdit(reference, face seam.FaceConfig) bool {
	reference.Families, face.Families = nil, nil
	return structureKey(reference) == structureKey(face)
}

// swapFamiliesLocked applies a families-only edit to the running face without
// a rebind. Calls already dispatched finish against the families they pinned;
// later calls see only the new ones. The face matches the edit once the swap is
// made, so a reconcile that could not read the role (recorded by SetFamilies,
// retried by the next list, call or watch read) does not refuse the edit.
func (r *Runtime) swapFamiliesLocked(face seam.FaceConfig, revision uint64, source string) error {
	previous := append([]string(nil), r.state.Families...)
	registry, mounted := r.mountFamiliesLocked(face)
	reconcileErr := r.server.SetFamilies(registry, NewPolicy(face, mounted), mounted)
	r.cfg.Face, r.cfg.ConfigRevision, r.cfg.Source = face, revision, source
	r.serving = cloneFace(face)
	r.state.ConfigRevision, r.state.Source = revision, source
	r.state.Cause = ""
	r.refreshHookStateLocked()
	r.failedKey, r.failedErr = "", nil
	r.faceLog().Info("tool face families swapped", "receipt", true, "rebind", false,
		"address", r.state.Address, "previous_families", previous, "families", mounted,
		"tool_set_reconciled", reconcileErr == nil, "config_revision", revision)
	return nil
}
