package main

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witnessed 2026-10-31: Teams showed "0 agents" while Admin listed Prime,
// because the directory enumerated the retired StandingAgentRevisions map.
// An agent in the Palace must list with that map nil.
func TestConfiguredAgentRoutesListPalaceAgentsWithoutRevisionMap(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	palace, err := palacestore.Open(ctx, filepath.Join(t.TempDir(), "palace"), "gormlin", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = palace.Close() })
	if err := palace.EnsureAgentsDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	ensureStandingAgentEntries(ctx, palace, log)
	cfg := config.Defaults()
	cfg.StandingAgentRevisions = nil
	authority := config.NewAuthority(cfg, log)
	authority.SetStandingAgentEntries(palace)
	// Routes are read under the transcript commit owner, so the store is opened
	// the way boot opens it: homes first, then <data root>/transcripts.
	root := t.TempDir()
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	store := conversation.NewStore(h, log)
	if err := store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}

	got, err := readConfiguredAgentRoutes(ctx, authority, store, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.definitions) != 1 || got.definitions[0].StandingAgentID != seam.StandingAgentID {
		t.Fatalf("definitions = %+v, refusals = %v", got.definitions, got.refusals)
	}
}
