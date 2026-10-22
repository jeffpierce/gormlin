package appdata

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func TestAdoptMatchesSelectedLedgerAcrossRootAliasAndPreservesSpelling(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory symlink semantics are platform-specific")
	}
	root := t.TempDir()
	alias := filepath.Join(filepath.Dir(root), filepath.Base(root)+"-profile-alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	ledgerPath := filepath.Join(root, "nested", "active.db")
	db, err := ledger.Open(context.Background(), ledgerPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "adopted")
	receipt, err := Adopt(context.Background(), Options{SourceRoot: alias, TargetRoot: target, SourceLedgerPath: ledgerPath})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.SourceRoot != alias || receipt.SourceLedgerRelative != filepath.ToSlash(filepath.Join("nested", "active.db")) {
		t.Fatalf("adoption lost selected source spelling or relative ledger: %+v", receipt)
	}
	if _, err := os.Stat(filepath.Join(target, "nested", "active.db")); err != nil {
		t.Fatalf("selected ledger was not copied: %v", err)
	}
	second, err := Adopt(context.Background(), Options{SourceRoot: alias, TargetRoot: target, SourceLedgerPath: ledgerPath})
	if err != nil || second.Outcome != "recovered_published_copy" || second.CopyID != receipt.CopyID {
		t.Fatalf("alias spelling did not match published lineage: %+v err=%v", second, err)
	}
}

func TestAdoptRejectsSelectedSymlinkOutsideSource(t *testing.T) {
	source, outside := t.TempDir(), t.TempDir()
	foreign := filepath.Join(outside, "operator-owned.db")
	if err := os.WriteFile(foreign, []byte("leave untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	redirect := filepath.Join(source, "selected.db")
	if err := os.Symlink(foreign, redirect); err != nil {
		t.Skipf("file symlink unavailable: %v", err)
	}
	target := filepath.Join(t.TempDir(), "adopted")
	_, err := Adopt(context.Background(), Options{SourceRoot: source, TargetRoot: target, SourceLedgerPath: redirect})
	if err == nil || !strings.Contains(err.Error(), "outside the explicit source root") {
		t.Fatalf("outside ledger redirect accepted: %v", err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("failed validation changed target: %v", err)
	}
	if data, err := os.ReadFile(foreign); err != nil || string(data) != "leave untouched" {
		t.Fatalf("external ledger target changed: %q, %v", data, err)
	}
}
