package main

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The project lead, 2026-10-27: "the default agent has no clue what to make the default
// role and soul". A profile with no agent_def gets one at boot, made of a
// soul, a role and an agent_instructions entry, and a second boot adds nothing.
func TestBootSeedsTheDefaultAgentOnce(t *testing.T) {
	ctx := context.Background()
	palace, err := palacestore.Open(ctx, filepath.Join(t.TempDir(), "palace"), "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = palace.Close() })
	if err := palace.EnsureAgentsDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	ensureStandingAgentEntries(ctx, palace, log)
	ensureStandingAgentEntries(ctx, palace, log)

	defs, err := palace.AgentDefEntries(ctx, seam.StandingAgentID)
	if err != nil || len(defs) != 1 {
		t.Fatalf("agent_def entries = %d, %v", len(defs), err)
	}
	agent, err := palace.ReadStandingAgent(ctx, seam.StandingAgentID)
	if err != nil || agent == nil || agent.SoulEntry == 0 || agent.RoleEntry == 0 || agent.InstructionsEntry == 0 || !agent.Standing {
		t.Fatalf("default agent = %+v, %v", agent, err)
	}
	if !strings.Contains(agent.Instructions, "never search the filesystem") {
		t.Fatalf("default instructions do not say where agent entries live: %q", agent.Instructions)
	}
}
