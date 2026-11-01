package config_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
)

// Witnessed 2026-10-31 (four-homes-19): a profile copied by hand and launched
// with --data-root wrote its transcripts, logs, caches and Palace into the
// original folder, because settings.json still named the old DataRoot.
func TestCopiedProfileFollowsTheOpenedRoot(t *testing.T) {
	ctx, log := context.Background(), slog.New(slog.DiscardHandler)
	original, copied, palace := t.TempDir(), t.TempDir(), t.TempDir()
	seed := config.Defaults().WithDataRoot(original)
	seed.BootstrapConfigPath = filepath.Join(original, "gormlin.json")
	seed.MemoryDatabaseDirectory = palace
	open(t, ctx, original, seed, log).Close()
	data, err := os.ReadFile(filepath.Join(original, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copied, "settings.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	next := config.Defaults().WithDataRoot(copied)
	next.BootstrapConfigPath = filepath.Join(copied, "gormlin.json")
	a := open(t, ctx, copied, next, log)
	defer a.Close()
	got := a.Current().Config
	if got.DataRoot != copied || got.ShellUDF != filepath.Join(copied, "shell-udf") || got.BootstrapConfigPath != next.BootstrapConfigPath {
		t.Fatalf("copied profile kept the old paths: root=%q shell=%q bootstrap=%q", got.DataRoot, got.ShellUDF, got.BootstrapConfigPath)
	}
	if got.MemoryDatabaseDirectory != palace {
		t.Fatalf("explicit Palace folder was not kept: %q", got.MemoryDatabaseDirectory)
	}
}

func open(t *testing.T, ctx context.Context, root string, seed config.Config, log *slog.Logger) *config.Authority {
	t.Helper()
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	a, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
