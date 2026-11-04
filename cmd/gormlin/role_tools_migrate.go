package main

import (
	"context"
	"log/slog"
	"strings"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// migrateRetiredRoleTools is the one place stored roles that name tools retired
// by the DESIGN 6.7 fold get the new names, before any turn reads them. Each
// affected role entry is rewritten once through the ordinary Palace write; the
// next boot finds nothing to change. A role that cannot be read or written is
// left as it was and logged, and its turns refuse with role_tools_invalid.
func migrateRetiredRoleTools(ctx context.Context, palace *palacestore.Store, log *slog.Logger) {
	if palace == nil {
		return
	}
	ctx = seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "migrate_retired_role_tools"})
	agents, _, err := palace.ListStandingAgents(ctx)
	if err != nil {
		log.Warn("retired role tools migration skipped: agents unreadable", "module", "agents", "error", err.Error())
		return
	}
	for _, agent := range agents {
		if agent.Tools == nil || agent.RoleEntry == 0 {
			continue
		}
		role, err := palace.Get(ctx, palacestore.AgentsDatabase, agent.RoleEntry)
		if err != nil || role.IsArchived {
			continue
		}
		list, prose, err := standingagent.ParseRoleTools(role.Content)
		if err != nil || list == nil {
			continue
		}
		rewritten, changes := standingagent.RewriteRetiredTools(list)
		if len(changes) == 0 {
			continue
		}
		_, err = palace.Set(ctx, palacestore.AgentsDatabase, seam.PalaceMemory{ID: role.ID, MemoryType: role.MemoryType, Subject: role.Subject,
			Content: standingagent.FormatRoleTools(rewritten, prose), Keywords: role.Keywords, Tags: role.Tags, Foundational: role.Foundational})
		if err != nil {
			log.Warn("retired role tools rewrite failed; role left unchanged", "effect", "old_role_tools_remain", "module", "agents", "standing_agent_id", agent.StandingAgentID,
				"role_entry", role.ID, "error", err.Error())
			continue
		}
		parts := make([]string, 0, len(changes))
		for _, c := range changes {
			parts = append(parts, c.Retired+" -> "+strings.Join(c.Became, ","))
		}
		log.Info("role tool names migrated to the DESIGN 6.7 families", "module", "agents", "receipt", true, "decision_point", "role_tools_migration",
			"standing_agent_id", agent.StandingAgentID, "role_entry", role.ID, "rewritten", strings.Join(parts, "; "))
	}
}
