package config_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
)

func TestLocateProfileLedgerAcceptsSymlinkedSourceRootSpelling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory symlink semantics are platform-specific")
	}
	root := t.TempDir()
	alias := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	custom := filepath.Join(alias, "nested", "custom-authority.db")
	createLocatedAuthority(t, ctx, alias, custom, log)
	fresh, _, err := config.Seed(config.Flags{DataRoot: alias}, log)
	if err != nil {
		t.Fatal(err)
	}
	got, err := config.LocateProfileLedger(ctx, alias, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if got.LedgerPath != custom || got.DataRoot != alias || got.BootstrapConfigPath != filepath.Join(alias, "gormlin.json") {
		t.Fatalf("locator lost selected alias or canonical profile root: path=%q root=%q bootstrap=%q", got.LedgerPath, got.DataRoot, got.BootstrapConfigPath)
	}
}

func TestLocateProfileLedgerStillRejectsSymlinkRedirectOutsideSource(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	foreign := filepath.Join(outside, "operator-owned.db")
	if err := os.WriteFile(foreign, []byte("leave this file alone"), 0o600); err != nil {
		t.Fatal(err)
	}
	redirect := filepath.Join(root, "ledger.db")
	if err := os.Symlink(foreign, redirect); err != nil {
		t.Skipf("file symlink unavailable: %v", err)
	}
	seed, _, err := config.Seed(config.Flags{DataRoot: root}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	seed.LedgerPath = redirect
	if _, err := config.LocateProfileLedger(context.Background(), root, seed); err == nil || !strings.Contains(err.Error(), "outside the source tree") {
		t.Fatalf("outside symlink redirect was accepted: %v", err)
	}
	if data, err := os.ReadFile(foreign); err != nil || string(data) != "leave this file alone" {
		t.Fatalf("outside ledger target changed: %q, %v", data, err)
	}
}
