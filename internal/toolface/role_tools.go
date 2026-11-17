// Gormlin-native; nothing ported.
//
// role_tools.go makes a face serve its role's tools (project lead, 2026-11-01). The
// face names a standing agent (FaceConfig.Role); every tools/list and
// tools/call asks the resolver for that role's admitted set, which is the same
// set a turn of that agent gets. Registry.Run enforces it on the call; the list
// is narrowed here so a caller is not offered what it cannot run.
package toolface

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/statewatch"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// RoleToolsFunc resolves the admitted tool set of a role against the tools a
// face actually serves. A nil set admits everything (Prime, or a role with no
// list). An error means the role cannot be resolved right now, and the face
// refuses rather than serve a guess.
type RoleToolsFunc func(ctx context.Context, role string, registry *tools.Registry) (*tools.AdmittedTools, error)

// RoleRevisionFunc answers, cheaply, whether role may have changed: an opaque
// token, compared for equality only, that changes whenever the store the role
// is read from changes. It may change for an edit to some other role; the face
// then reads its own role and finds nothing moved. A role whose tools cannot
// change by an edit may answer a constant. A face given none reads its role on
// each watch wake instead (face_mcp_watch.go).
type RoleRevisionFunc func(ctx context.Context, role string) (string, error)

// RoleChangesFunc subscribes a face's role watch to the store role is read
// from: the signal is raised after each write to that store, so the watch reads
// only when something may have changed. A role whose tools cannot change by an
// edit may answer nil, and the watch then waits on nothing. The watch closes
// the signal when its last listener leaves.
type RoleChangesFunc func(role string) *statewatch.Signal

// admitted resolves this face's role against registry for one request. It
// logs nothing: each consumer records a failure exactly once, with its cause
// and what it was doing (logRoleUnavailable).
func (s *Server) admitted(ctx context.Context, registry *tools.Registry) (*tools.AdmittedTools, error) {
	if s.opts.RoleTools == nil {
		return nil, nil
	}
	return s.opts.RoleTools(ctx, s.opts.Role, registry)
}

// logRoleUnavailable is the one record of a role that could not be resolved
// for one list, call or watch read.
func (s *Server) logRoleUnavailable(trigger string, err error) {
	s.log().Error("tool face could not resolve its role's tools", "effect", "role_tools_unavailable", "receipt", true,
		"role", s.opts.Role, "trigger", trigger, "decision", "refused", "cause", err.Error())
}
