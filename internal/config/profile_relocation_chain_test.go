package config_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/appdata"
	"github.com/jeffpierce/gormlin/internal/config"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

func TestRepeatedProfileAdoptionRebasesPersistedAncestorPaths(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	base := t.TempDir()
	first := filepath.Join(base, "first")
	second := filepath.Join(base, "second")
	third := filepath.Join(base, "third")
	seed, _, err := config.Seed(config.Flags{DataRoot: first}, log)
	if err != nil {
		t.Fatal(err)
	}
	firstLedger, err := ledger.Open(ctx, seed.LedgerPath, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = firstLedger.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	authority, err := config.OpenAuthority(ctx, firstLedger, seed, log)
	if err != nil {
		t.Fatal(err)
	}
	authority.Close()
	firstIdentity := firstLedger.Identity()
	if err = firstLedger.Close(); err != nil {
		t.Fatal(err)
	}

	firstReceipt, err := appdata.Adopt(ctx, appdata.Options{SourceRoot: first, TargetRoot: second})
	if err != nil || firstReceipt.LedgerBackup == nil {
		t.Fatalf("first adoption receipt=%+v err=%v", firstReceipt, err)
	}
	secondLedgerPath := filepath.Join(second, "ledger", "gormlin-ledger.db")
	secondBefore := hashProfileFile(t, secondLedgerPath)
	secondReceipt, err := appdata.Adopt(ctx, appdata.Options{SourceRoot: second, TargetRoot: third, SourceLedgerPath: secondLedgerPath})
	if err != nil || secondReceipt.LedgerBackup == nil || len(secondReceipt.RelocationRoots) != 2 {
		t.Fatalf("second adoption receipt=%+v err=%v", secondReceipt, err)
	}
	markerPath := filepath.Join(third, ".gormlin-adoption-v1.json")
	marker, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	var oldLineage map[string]any
	if err = json.Unmarshal(marker, &oldLineage); err != nil {
		t.Fatal(err)
	}
	delete(oldLineage, "relocation_roots")
	marker, err = json.Marshal(oldLineage)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(markerPath, marker, 0o600); err != nil {
		t.Fatal(err)
	}
	recoveredReceipt, err := appdata.Adopt(ctx, appdata.Options{SourceRoot: second, TargetRoot: third, SourceLedgerPath: secondLedgerPath})
	if err != nil || recoveredReceipt.Outcome != "recovered_published_copy" || len(recoveredReceipt.RelocationRoots) != 2 {
		t.Fatalf("legacy target recovery receipt=%+v err=%v", recoveredReceipt, err)
	}
	thirdLedgerPath := filepath.Join(third, "ledger", "gormlin-ledger.db")
	thirdLedger, err := ledger.Open(ctx, thirdLedgerPath, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = thirdLedger.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	thirdSeed, _, err := config.Seed(config.Flags{DataRoot: third}, log)
	if err != nil {
		t.Fatal(err)
	}
	options := config.InitialSeedOptions{ProfileRelocation: &config.ProfileRelocation{OwnerIdentity: "test.profile-chain",
		SourceRoot: recoveredReceipt.SourceRoot, TargetRoot: recoveredReceipt.TargetRoot, AdoptionReceipt: recoveredReceipt}}
	authority, err = config.OpenAuthorityWithOptions(ctx, thirdLedger, thirdSeed, options, log)
	if err != nil {
		t.Fatalf("third-root authority open: %v", err)
	}
	snapshot, err := authority.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Config.DataRoot != third || snapshot.Config.BootstrapConfigPath != filepath.Join(third, "gormlin.json") ||
		snapshot.Config.LedgerPath != thirdLedgerPath || snapshot.Config.ShellUDF != filepath.Join(third, "shell-udf") ||
		snapshot.Config.MemoryDatabaseDirectory != filepath.Join(third, "memory") {
		t.Fatalf("third-root config paths were not rebased: %+v", snapshot.Config)
	}
	if thirdLedger.Identity() != firstIdentity {
		t.Fatalf("ledger identity changed across adoption: first=%s third=%s", firstIdentity, thirdLedger.Identity())
	}
	authority.Close()
	if got := hashProfileFile(t, secondLedgerPath); got != secondBefore {
		t.Fatalf("second-hop source changed: before=%x after=%x", secondBefore, got)
	}
	if err = thirdLedger.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(third, ".gormlin-adoption-v1.json")); err != nil {
		t.Fatalf("third profile did not retain adoption lineage: %v", err)
	}
}

func TestProfileRelocationAcceptsLongVerifiedLineage(t *testing.T) {
	base := t.TempDir()
	roots := make([]string, 40)
	for i := range roots {
		roots[i] = filepath.Join(base, fmt.Sprintf("profile-%02d", i))
	}
	target := filepath.Join(base, "release")
	seed := config.Config{DataRoot: roots[0], BootstrapConfigPath: filepath.Join(roots[0], "gormlin.json"),
		LedgerPath: filepath.Join(roots[0], "ledger", "gormlin-ledger.db"), ShellUDF: filepath.Join(roots[0], "shell-udf"),
		MemoryDatabaseDirectory: filepath.Join(roots[0], "memory")}
	receipt := appdata.Receipt{Outcome: "copied", SourceRoot: roots[len(roots)-1], TargetRoot: target, CopyID: "long-lineage",
		LedgerBackup: &ledger.BackupManifest{LedgerIdentity: "retained-ledger", IntegrityCheck: "ok"}, RelocationRoots: roots}
	relocated, err := config.RelocateProfilePaths(seed, &config.ProfileRelocation{OwnerIdentity: "long-lineage-test",
		SourceRoot: receipt.SourceRoot, TargetRoot: target, AdoptionReceipt: receipt})
	if err != nil {
		t.Fatalf("long verified lineage rejected: %v", err)
	}
	if relocated.LedgerPath != filepath.Join(target, "ledger", "gormlin-ledger.db") {
		t.Fatalf("ancestor ledger path=%q", relocated.LedgerPath)
	}
}
