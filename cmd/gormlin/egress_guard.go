package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// newEgressGuard reads each agent's egress row live from the config authority,
// so an Admin edit applies to the next agent call.
func newEgressGuard(authority *config.Authority, log *slog.Logger) *egress.Guard {
	return &egress.Guard{Log: log, Security: func() seam.SecurityConfig {
		security, _ := authority.Security()
		return security
	},
		FullAccess: func(ctx context.Context) bool {
			return tools.ExecutionContextFrom(ctx).PermissionTier.Tier == seam.PermissionTierFull
		}}
}

// agentRoleTools reads an agent's role tool list as it is now. A nil list
// (no tools line, or no agent_def yet) grants every tool.
func agentRoleTools(authority *config.Authority) func(context.Context, string) (*[]string, error) {
	return func(ctx context.Context, agent string) (*[]string, error) {
		definition, err := authority.ResolveStandingAgent(ctx, seam.ConfigRevision{}, seam.OpaqueID(agent))
		if err != nil || definition == nil {
			return nil, err
		}
		return definition.Tools, nil
	}
}
