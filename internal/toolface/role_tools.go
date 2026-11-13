// W-native; no quarry provenance.
//
// role_tools.go makes a face serve its role's tools (project lead, 2026-11-01). The
// face names a standing agent (FaceConfig.Role); every tools/list and
// tools/call asks the resolver for that role's admitted set, which is the same
// set a turn of that agent gets. Registry.Run enforces it on the call; the list
// is narrowed here so a caller is not offered what it cannot run.
package toolface

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const codeInternalError = -32603

// RoleToolsFunc resolves the admitted tool set of a role against the tools a
// face actually serves. A nil set admits everything (Prime, or a role with no
// list). An error means the role cannot be resolved right now, and the face
// refuses rather than serve a guess.
type RoleToolsFunc func(ctx context.Context, role string, registry *tools.Registry) (*tools.AdmittedTools, error)

// admitted resolves this face's role for one request.
func (s *Server) admitted(ctx context.Context) (*tools.AdmittedTools, error) {
	if s.opts.RoleTools == nil {
		return nil, nil
	}
	set, err := s.opts.RoleTools(ctx, s.opts.Role, s.opts.Registry)
	if err != nil {
		s.log().Error("tool face could not resolve its role's tools", "effect", "role_tools_unavailable", "receipt", true, "role", s.opts.Role,
			"decision", "refused", "cause", err.Error())
	}
	return set, err
}
