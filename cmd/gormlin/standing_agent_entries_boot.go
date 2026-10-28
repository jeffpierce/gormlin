package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Default entries for an agent that has none. Jeff can replace any of them;
// they are ordinary agents-database entries.
const (
	defaultSoul         = "You are Gormlin's default agent: direct, warm and honest. You say what you know, what you don't, and what you did."
	defaultRole         = "You are the operator's primary agent in Gormlin. You talk with them, use Gormlin's tools on their behalf, and keep them in control."
	defaultInstructions = "Your soul, role and agent instructions are entries in the Palace agents database; your agent_def entry names them by number (the standing_agent tool lists them). " +
		"When the operator gives you a new soul, role or instructions, edit those entries with the palace tool. They never live in files, so never search the filesystem for them."
)

// ensureStandingAgentEntries gives the default agent its Palace entries (Jeff,
// 2026-10-27: "It takes a soul entry, a role entry, and agent_instructions
// entry"): when it has no agent_def it writes a soul, a role and an
// agent_instructions entry plus the agent_def that names them. Nothing is
// carried over from the deleted ledger. A failure is logged and never stops
// boot.
func ensureStandingAgentEntries(ctx context.Context, palace *palacestore.Store, log *slog.Logger) {
	if palace == nil {
		return
	}
	ctx = seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "ensure_standing_agent_entries"})
	existing, err := palace.AgentDefEntries(ctx, seam.StandingAgentID)
	if err != nil {
		log.Warn("default agent entries unreadable; seeding skipped", "module", "agents", "standing_agent_id", seam.StandingAgentID, "error", err.Error())
		return
	}
	if len(existing) != 0 {
		for _, entry := range existing {
			convertOldShapeAgentDef(ctx, palace, entry, log)
		}
		return
	}
	entries, err := writeAgentEntries(ctx, palace, seam.StandingAgentID, "Prime", true, true, defaultSoul, defaultRole, defaultInstructions, 0)
	logAgentEntries(log, "default agent seeded with Palace entries", seam.StandingAgentID, entries, err)
}

type agentEntryNumbers struct{ agentDef, soul, role, instructions int64 }

// writeAgentEntries saves each nonempty text as its own agents entry and then
// the agent_def naming them. reuse, when set, is an existing agent_def entry
// rewritten in place so its number stays the same.
func writeAgentEntries(ctx context.Context, palace *palacestore.Store, id seam.OpaqueID, name string, enabled, standing bool, soul, role, instructions string, reuse int64) (agentEntryNumbers, error) {
	var out agentEntryNumbers
	save := func(memoryType, text string) (int64, error) {
		if strings.TrimSpace(text) == "" {
			return 0, nil
		}
		saved, err := palace.Set(ctx, palacestore.AgentsDatabase, seam.PalaceMemory{MemoryType: memoryType, Subject: string(id) + " " + memoryType, Content: text})
		return saved.ID, err
	}
	var err error
	if out.soul, err = save("soul", soul); err != nil {
		return out, err
	}
	if out.role, err = save("role", role); err != nil {
		return out, err
	}
	if out.instructions, err = save("agent_instructions", instructions); err != nil {
		return out, err
	}
	if strings.TrimSpace(name) == "" {
		name = string(id)
	}
	body := []string{fmt.Sprintf("name: %q", name), fmt.Sprintf("enabled: %t", enabled), fmt.Sprintf("standing: %t", standing)}
	for _, entry := range []struct {
		key string
		n   int64
	}{{"soul", out.soul}, {"role", out.role}, {"agent_instructions", out.instructions}} {
		if entry.n > 0 {
			body = append(body, fmt.Sprintf("%s: %d", entry.key, entry.n))
		}
	}
	saved, err := palace.Set(ctx, palacestore.AgentsDatabase, seam.PalaceMemory{ID: reuse, MemoryType: "agent_def", Subject: string(id), Content: strings.Join(body, "\n") + "\n"})
	out.agentDef = saved.ID
	return out, err
}

func logAgentEntries(log *slog.Logger, msg string, id seam.OpaqueID, entries agentEntryNumbers, err error) {
	if err != nil {
		log.Warn(msg+" failed", "module", "agents", "standing_agent_id", id, "error", err.Error())
		return
	}
	log.Info(msg, "module", "agents", "receipt", true, "standing_agent_id", id, "agent_def_entry", entries.agentDef,
		"soul_entry", entries.soul, "role_entry", entries.role, "agent_instructions_entry", entries.instructions)
}
