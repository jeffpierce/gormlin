package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Default entries for an agent that has none. The project lead can replace any of them;
// they are ordinary agents-database entries.
const (
	defaultSoul         = "You are Gormlin's default agent: direct, warm and honest. You say what you know, what you don't, and what you did."
	defaultRole         = "You are the operator's primary agent in Gormlin. You talk with them, use Gormlin's tools on their behalf, and keep them in control."
	defaultInstructions = "Your soul, role and agent instructions are entries in the Palace agents database; your agent_def entry names them by number (the agents tool lists them). " +
		"When the operator gives you a new soul, role or instructions, edit those entries with the palace tool. They never live in files, so never search the filesystem for them."
)

// ensureStandingAgentEntries gives the default agent its Palace entries (project lead,
// 2026-10-27: "It takes a soul entry, a role entry, and agent_instructions
// entry"): when it has no agent_def it writes a soul, a role and an
// agent_instructions entry plus the agent_def that names them. A failure is logged and never stops
// boot.
func ensureStandingAgentEntries(ctx context.Context, palace *palacestore.Store, log *slog.Logger) {
	if palace == nil {
		return
	}
	ctx = seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "ensure_standing_agent_entries"})
	convertOldShapeAgentDefs(ctx, palace, log)
	existing, err := palace.AgentDefEntries(ctx, seam.StandingAgentID)
	if err != nil {
		log.Warn("default agent entries unreadable; seeding skipped", "module", "agents", "standing_agent_id", seam.StandingAgentID, "error", err.Error())
		return
	}
	if len(existing) != 0 {
		return
	}
	entries, err := writeAgentEntries(ctx, palace, seam.StandingAgentID, "Prime", true, true, defaultSoul, defaultRole, defaultInstructions, 0)
	logAgentEntries(log, "default agent seeded with Palace entries", seam.StandingAgentID, entries, err)
}

type agentEntryNumbers struct{ agentDef, soul, role, instructions int64 }

// writeAgentEntries atomically saves each nonempty text and the agent_def
// naming them, so retry never duplicates a partially persisted seed. reuse, when set, is an existing agent_def entry
// rewritten in place so its number stays the same.
func writeAgentEntries(ctx context.Context, palace *palacestore.Store, id seam.OpaqueID, name string, enabled, standing bool, soul, role, instructions string, reuse int64) (agentEntryNumbers, error) {
	if strings.TrimSpace(name) == "" {
		name = string(id)
	}
	definition := seam.PalaceMemory{ID: reuse, MemoryType: "agent_def", Subject: string(id),
		Content: fmt.Sprintf("name: %q\nenabled: %t\nstanding: %t\n", name, enabled, standing)}
	expected := ""
	if reuse != 0 {
		current, err := palace.Get(ctx, palacestore.AgentsDatabase, reuse)
		if err != nil {
			return agentEntryNumbers{}, err
		}
		expected = current.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
	saved, refs, err := palace.SaveAgentEntries(ctx, definition, map[string]string{
		"soul": soul, "role": role, "agent_instructions": instructions}, expected)
	return agentEntryNumbers{agentDef: saved.ID, soul: refs["soul"], role: refs["role"], instructions: refs["agent_instructions"]}, err
}

func logAgentEntries(log *slog.Logger, msg string, id seam.OpaqueID, entries agentEntryNumbers, err error) {
	if err != nil {
		log.Warn(msg+" failed", "module", "agents", "standing_agent_id", id, "error", err.Error())
		return
	}
	log.Info(msg, "module", "agents", "receipt", true, "standing_agent_id", id, "agent_def_entry", entries.agentDef,
		"soul_entry", entries.soul, "role_entry", entries.role, "agent_instructions_entry", entries.instructions)
}
