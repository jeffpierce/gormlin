package toolface

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PermissionTierReader reads the accepted operator configuration for one call.
// Implementations must read live authority state; callers do not cache it.
type PermissionTierReader func(context.Context) (seam.ResolvedPermissionTier, error)

// RuntimeConfig is everything one face needs to come up.
type RuntimeConfig struct {
	// Face is this face's selection from the configuration authority's
	// palace_tool_faces list. Face.ID is required: it names the face in every
	// receipt and is the writer stamp's principal.
	Face seam.FaceConfig
	// ConfigRevision and Source are provenance for the receipt: which
	// revision this selection came from, and whether it came from the stored
	// configuration or a launch flag.
	ConfigRevision uint64
	Source         string
	// ReadPermissionTier reads the current Admin default for each tools/call.
	ReadPermissionTier PermissionTierReader
	// Deps carries each mountable family's backing service. A family whose
	// service is nil is reported unavailable, never mounted.
	Deps FamilyDeps
	// RoleTools resolves the admitted tools of Face.Role on every list and
	// call. Required: a face with no resolver is refused at bind.
	RoleTools RoleToolsFunc
	// RoleRevision is the cheap "may the role have changed?" read the face's
	// role watch makes while a client listens for list changes. Nil makes the
	// watch read the role itself each time it wakes.
	RoleRevision RoleRevisionFunc
	// RoleChanges wakes that watch after each write to the role's store. Nil
	// leaves a role edit to reach a listening client on its next list or call.
	RoleChanges RoleChangesFunc
	// Permissions is the late-bound toolperm authority; nil leaves face calls
	// to the tier and the face policy alone (the headless path).
	Permissions *FacePermissions
	// Hook is mounted at POST /hook when Face.HookEnabled. HookFactory builds
	// one when Hook is nil, so a live edit that turns the hook on has a handler
	// to mount. Neither set with HookEnabled true is reported as an unavailable
	// hook rather than a silently absent path.
	Hook        http.Handler
	HookFactory func() http.Handler
	// Name, Version and Instructions populate the initialize response.
	Name, Version, Instructions string
	// SpillDir receives over-budget results. Empty disables spilling.
	SpillDir string
	// Log receives this face's records. Nil uses slog.Default().
	Log *slog.Logger
}
