package config_test

import (
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestComposerHistoryEntriesSurviveAuthorityReopen(t *testing.T) {
	ctx, root, log := t.Context(), t.TempDir(), slog.New(slog.DiscardHandler)
	seed := config.Defaults().WithDataRoot(root)
	a := open(t, ctx, root, seed, log)
	t.Cleanup(func() { a.Close() })

	initial, err := a.ReadConfig(ctx)
	if err != nil || initial.General.ComposerHistoryEntries != 1024 {
		t.Fatalf("fresh config.read history: %d, %v", initial.General.ComposerHistoryEntries, err)
	}
	size := 42
	receipt, err := a.ApplyConfig(ctx, seam.ConfigApplyCommand{
		CommandID: seam.NewOpaqueID(), Source: "admin",
		Patch: seam.ConfigPatch{General: &seam.GeneralPatch{ComposerHistoryEntries: &size}},
	})
	if err != nil || receipt.Outcome != "applied" {
		t.Fatalf("config.apply history: %s, %v", receipt.Outcome, err)
	}
	current, err := a.ReadConfig(ctx)
	if err != nil || current.General.ComposerHistoryEntries != size {
		t.Fatalf("live config.read history: %d, %v", current.General.ComposerHistoryEntries, err)
	}
	a.Close()
	a = open(t, ctx, root, seed, log)
	reopened, err := a.ReadConfig(ctx)
	if err != nil || reopened.General.ComposerHistoryEntries != size {
		t.Fatalf("reopened config.read history: %d, %v", reopened.General.ComposerHistoryEntries, err)
	}
	t.Logf("config.read=%d config.apply=%s live=%d reopened=%d", initial.General.ComposerHistoryEntries, receipt.Outcome, current.General.ComposerHistoryEntries, reopened.General.ComposerHistoryEntries)
}
