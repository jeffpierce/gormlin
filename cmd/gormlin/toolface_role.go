package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolface"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// faceRoleTools resolves a face's role to its admitted tools, read from the
// Palace agents database on every call so a role edit by Prime applies at once
// (project lead, 2026-11-01). Prime has every tool whatever its role says. A role with
// no tool list has every tool. A role that does not exist, or whose list does
// not resolve, is an error: the face refuses rather than serve a guess.
func faceRoleTools(store *palace.Store) toolface.RoleToolsFunc {
	return func(ctx context.Context, role string, registry *tools.Registry) (*tools.AdmittedTools, error) {
		if seam.OpaqueID(role) == seam.StandingAgentID {
			return tools.AdmitEverything(role), nil
		}
		if store == nil {
			return nil, errors.New("the Palace is unavailable, so the face's role cannot be read")
		}
		def, err := store.ReadStandingAgent(ctx, seam.OpaqueID(role))
		if err != nil {
			return nil, fmt.Errorf("role %s could not be read: %w", role, err)
		}
		if def == nil {
			return nil, fmt.Errorf("role %s has no agent_def in the agents database", role)
		}
		if def.Tools == nil {
			return tools.AdmitEverything(role), nil
		}
		if registry == nil {
			return nil, fmt.Errorf("role %s has a tool list but the face serves no tools", role)
		}
		return tools.ResolveServedAdmitted(role, *def.Tools, registry.Definitions())
	}
}
