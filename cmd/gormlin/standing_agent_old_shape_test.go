package main

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witnessed 2026-10-27 17:42 on a copy of the project lead's r99 profile: agents entry #5,
// an agent_def in the pre-2026-10-27 shape, was refused on every read
// ("persona is not an agent_def field"), so Main had no model choice. Boot
// converts it once and nothing in it is lost.
func TestBootConvertsAnOldShapeAgentDef(t *testing.T) {
	ctx := context.Background()
	palace, err := palacestore.Open(ctx, filepath.Join(t.TempDir(), "palace"), "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = palace.Close() })
	if err := palace.EnsureAgentsDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	save := func(m seam.PalaceMemory) int64 {
		saved, err := palace.Set(ctx, palacestore.AgentsDatabase, m)
		if err != nil {
			t.Fatal(err)
		}
		return saved.ID
	}
	soul := save(seam.PalaceMemory{MemoryType: "soul", Subject: "Sandy", Content: "the soul"})
	role := save(seam.PalaceMemory{MemoryType: "role", Subject: "Prime", Content: "the role"})
	old := "name: Prime\nenabled: true\nstanding: false\ndatabase: prime\npersona:\n  database: agents\n  memory_id: 1\n  digest: \"a2\"\n" +
		"role:\n  database: agents\n  memory_id: 2\n  digest: \"54\"\ninstructions: \"line one\\nline \\\"two\\\"\"\n"
	def := save(seam.PalaceMemory{MemoryType: "agent_def", Subject: string(seam.StandingAgentID), Content: old,
		Keywords: []string{"prime"}, Tags: []string{"standing"}, Foundational: true})

	ensureStandingAgentEntries(ctx, palace, slog.New(slog.DiscardHandler))

	rewritten, err := palace.Get(ctx, palacestore.AgentsDatabase, def)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rewritten.Keywords, []string{"prime"}) || !slices.Equal(rewritten.Tags, []string{"standing"}) || !rewritten.Foundational {
		t.Fatalf("the conversion dropped the entry's keywords %v, tags %v or foundational %v", rewritten.Keywords, rewritten.Tags, rewritten.Foundational)
	}

	agent, err := palace.ReadStandingAgent(ctx, seam.StandingAgentID)
	if err != nil || agent == nil {
		t.Fatalf("converted agent = %+v, %v", agent, err)
	}
	if agent.SoulEntry != soul || agent.RoleEntry != role || agent.InstructionsEntry == 0 {
		t.Fatalf("entries soul=%d role=%d instructions=%d, want soul=%d role=%d", agent.SoulEntry, agent.RoleEntry, agent.InstructionsEntry, soul, role)
	}
	if !strings.HasSuffix(agent.Instructions, "Agent instructions:\nline one\nline \"two\"") || agent.Database == nil || *agent.Database != "prime" {
		t.Fatalf("instructions %q database %v", agent.Instructions, agent.Database)
	}
}

// Witnessed 2026-11-06 10:04 on the project lead's Mac profile (0.9.979+06dd38bc): agents
// entry #2, the agent_def for "prime" (name, enabled, standing and inline
// instructions, no persona), was refused on every boot since 2026-10-27
// ("instructions is not an agent_def field") because the conversion only
// examined the default agent's agent_def. Every agent's old shape converts.
func TestBootConvertsAnotherAgentsOldShapeAgentDef(t *testing.T) {
	ctx := context.Background()
	palace, err := palacestore.Open(ctx, filepath.Join(t.TempDir(), "palace"), "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = palace.Close() })
	if err := palace.EnsureAgentsDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	old := "name: \"Prime\"\nenabled: true\nstanding: true\ninstructions: \"be direct\\nsay what you did\"\n"
	if _, err := palace.Set(ctx, palacestore.AgentsDatabase, seam.PalaceMemory{MemoryType: "agent_def", Subject: "prime", Content: old}); err != nil {
		t.Fatal(err)
	}

	ensureStandingAgentEntries(ctx, palace, slog.New(slog.DiscardHandler))

	agent, err := palace.ReadStandingAgent(ctx, "prime")
	if err != nil || agent == nil {
		t.Fatalf("converted agent = %+v, %v", agent, err)
	}
	if agent.InstructionsEntry == 0 || agent.Instructions != "Agent instructions:\nbe direct\nsay what you did" || !agent.Standing {
		t.Fatalf("instructions entry %d %q standing %v", agent.InstructionsEntry, agent.Instructions, agent.Standing)
	}
}
