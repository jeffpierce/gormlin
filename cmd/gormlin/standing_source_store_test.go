package main

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

func TestStandingAgentSourceLedgerRoundTrip(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "ledger.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err := l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	authority, err := config.OpenAuthority(ctx, l, config.Defaults().WithDataRoot(root), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	store, err := palace.Open(ctx, filepath.Join(root, "palace"), "gormlin", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureAgentsDatabase(ctx); err != nil {
		t.Fatal(err)
	}
	saved, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{
		CommandID: "agent-source-save", Database: "agents", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "agent_def", Subject: "worker:one",
			Content: "name: One\nenabled: true\nstanding: true\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	captured, err := store.CaptureStandingAgent(ctx, seam.StandingAgentCapture{
		StandingAgentID: "worker:one", Database: "agents", MemoryID: saved.Memory.ID,
		ExpectedUpdatedAt: saved.Memory.UpdatedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	digest, err := standingagent.PalaceDefinitionDigest("worker:one", 1, captured.Body)
	if err != nil {
		t.Fatal(err)
	}
	source := seam.StandingAgentElectedSource{StandingAgentID: "worker:one", Revision: 1,
		ConfigRevision: 1, Reference: captured.Reference, BodyDigest: captured.BodyDigest, DefinitionDigest: digest}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := standingagent.WriteSourceTx(ctx, tx, source); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	read, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	got, err := standingagent.ReadSource(ctx, read, source.StandingAgentID, source.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if *got != source {
		t.Fatalf("election reference changed after ledger round trip: %+v", got)
	}
	body, err := store.ResolveStandingAgentCapture(ctx, *got)
	if err != nil || body.Name == nil || *body.Name != "One" {
		t.Fatalf("durable elected reference did not resolve: %+v %v", body, err)
	}
}
