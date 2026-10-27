package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/ledger"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// Default entries for an agent that has none. Jeff can replace any of them;
// they are ordinary agents-database entries.
const (
	defaultSoul         = "You are Gormlin's default agent: direct, warm and honest. You say what you know, what you don't, and what you did."
	defaultRole         = "You are the operator's primary agent in Gormlin. You talk with them, use Gormlin's tools on their behalf, and keep them in control."
	defaultInstructions = "Your soul, role and agent instructions are entries in the Palace agents database; your agent_def entry names them by number (the standing_agent tool lists them). " +
		"When the operator gives you a new soul, role or instructions, edit those entries with the palace tool. They never live in files, so never search the filesystem for them."
)

// ensureStandingAgentEntries gives every agent its Palace entries (Jeff,
// 2026-10-27: "It takes a soul entry, a role entry, and agent_instructions
// entry"). Once per agent it moves a definition the retired ledger tables held
// into a soul, a role and an agent_instructions entry plus an agent_def that
// names them, and it never leaves the default agent blank. A failure is logged
// and never stops boot.
func ensureStandingAgentEntries(ctx context.Context, db *ledger.Ledger, palace *palacestore.Store, log *slog.Logger) {
	if palace == nil {
		return
	}
	ctx = seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "ensure_standing_agent_entries"})
	if db != nil {
		if tx, err := db.BeginRead(ctx); err == nil {
			legacy, readErr := standingagent.ReadLegacyDefinitions(ctx, tx)
			_ = tx.Close()
			if readErr != nil {
				log.Warn("standing agent ledger definitions unreadable", "module", "agents", "error", readErr.Error())
			}
			for _, def := range legacy {
				moveLegacyAgent(ctx, palace, def, log)
			}
		}
	}
	existing, err := palace.AgentDefEntries(ctx, seam.StandingAgentID)
	if err != nil || len(existing) != 0 {
		return
	}
	entries, err := writeAgentEntries(ctx, palace, seam.StandingAgentID, "Prime", true, true, defaultSoul, defaultRole, defaultInstructions, 0)
	logAgentEntries(log, "default agent seeded with Palace entries", seam.StandingAgentID, entries, err)
}

func moveLegacyAgent(ctx context.Context, palace *palacestore.Store, def standingagent.LegacyDefinition, log *slog.Logger) {
	id := seam.OpaqueID(def.StandingAgentID)
	defs, err := palace.AgentDefEntries(ctx, id)
	if err != nil {
		return
	}
	reuse := int64(0)
	switch len(defs) {
	case 0:
	case 1:
		if _, decodeErr := standingagent.DecodeAgentDef([]byte(defs[0].Content)); decodeErr == nil {
			return // already the three-entry form
		}
		reuse = defs[0].ID
	default:
		return // duplicates are the operator's call; the reader names them
	}
	name, instructions := def.DisplayName, def.Instructions
	soulDB, soulID, roleDB, roleID := def.PersonaDatabase, def.PersonaMemory, def.RoleDatabase, def.RoleMemory
	if reuse != 0 {
		old := standingagent.ReadLegacyAgentDef(defs[0].Content)
		if old.Name != "" {
			name = old.Name
		}
		if old.HasPersonaOrRoleOrInstructions {
			instructions = old.Instructions
			soulDB, soulID, roleDB, roleID = old.PersonaDatabase, old.PersonaMemoryID, old.RoleDatabase, old.RoleMemoryID
		}
	}
	soul := legacyText(ctx, palace, soulDB, soulID)
	role := legacyText(ctx, palace, roleDB, roleID)
	entries, err := writeAgentEntries(ctx, palace, id, name, def.Enabled, id == seam.StandingAgentID, soul, role, instructions, reuse)
	logAgentEntries(log, "standing agent moved to Palace entries", id, entries, err)
}

// legacyText reads the text of an old persona/role reference.
func legacyText(ctx context.Context, palace *palacestore.Store, database string, id int64) string {
	if id < 1 {
		return ""
	}
	if database == "" {
		database = palacestore.AgentsDatabase
	}
	memory, err := palace.ReadMemory(ctx, database, id)
	if err != nil {
		return ""
	}
	return memory.Content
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
