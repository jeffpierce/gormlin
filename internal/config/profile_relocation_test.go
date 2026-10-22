package config_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/appdata"
	"github.com/jeffpierce/gormlin/internal/config"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

func TestCopiedProfileRelocatesTypedPathsOnceAndRecoversInterruptedTarget(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	base := t.TempDir()
	source, target := filepath.Join(base, "legacy"), filepath.Join(base, "release")
	ledgerSource := filepath.Join(source, "custom", "db", "authority.sqlite")
	ledgerTarget := filepath.Join(target, "custom", "db", "authority.sqlite")
	if err := os.MkdirAll(filepath.Dir(ledgerSource), 0o700); err != nil {
		t.Fatal(err)
	}
	externalHome := filepath.Join(base, "operator", ".codex")
	externalClaude := filepath.Join(base, "operator", ".claude", "credentials.json")
	file, err := json.Marshal(map[string]any{"ledger_path": ledgerSource,
		"shell_udf":                 filepath.Join(source, "custom", "shell-udf"),
		"memory_database_directory": filepath.Join(source, "custom", "memory"),
		"codex_home":                externalHome, "claude_credentials_path": externalClaude})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "gormlin.json"), file, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "operator-note.txt"), []byte("source version"), 0o600); err != nil {
		t.Fatal(err)
	}
	sourceSeed, _, err := config.Seed(config.Flags{DataRoot: source}, log)
	if err != nil {
		t.Fatal(err)
	}
	sourceLedger, err := ledger.Open(ctx, ledgerSource, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = sourceLedger.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	sourceAuthority, err := config.OpenAuthority(ctx, sourceLedger, sourceSeed, log)
	if err != nil {
		t.Fatal(err)
	}
	sourceAuthority.Close()
	if err := sourceLedger.Close(); err != nil {
		t.Fatal(err)
	}
	sourceHash := hashProfileFile(t, ledgerSource)
	if err := os.MkdirAll(filepath.Join(target, "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "logs", "boot.log"), []byte("keep log"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "operator-note.txt"), []byte("target version"), 0o600); err != nil {
		t.Fatal(err)
	}
	receipt, err := appdata.Adopt(ctx, appdata.Options{SourceRoot: source, TargetRoot: target, SourceLedgerPath: ledgerSource})
	if err != nil || receipt.Outcome != "recovered_interrupted_target" || receipt.LedgerBackup == nil {
		t.Fatalf("adoption receipt=%+v err=%v", receipt, err)
	}
	if got := hashProfileFile(t, ledgerSource); got != sourceHash {
		t.Fatalf("source ledger changed: before=%s after=%s", sourceHash, got)
	}
	assertProfileBytes(t, filepath.Join(target, "logs", "boot.log"), "keep log")
	assertProfileBytes(t, filepath.Join(target, "operator-note.txt"), "source version")
	assertProfileBytes(t, filepath.Join(target, ".gormlin-adoption-conflicts", "source", "operator-note.txt"), "source version")
	assertProfileBytes(t, filepath.Join(target, ".gormlin-adoption-conflicts", "target", "operator-note.txt"), "target version")
	recoveredReceipt, err := appdata.Adopt(ctx, appdata.Options{SourceRoot: source, TargetRoot: target, SourceLedgerPath: ledgerSource})
	if err != nil || recoveredReceipt.Outcome != "recovered_published_copy" || recoveredReceipt.CopyID != receipt.CopyID || recoveredReceipt.LedgerBackup == nil {
		t.Fatalf("post-publish restart receipt=%+v err=%v", recoveredReceipt, err)
	}

	targetSeed, _, err := config.Seed(config.Flags{DataRoot: target}, log)
	if err != nil {
		t.Fatal(err)
	}
	relocation := &config.ProfileRelocation{OwnerIdentity: "rq19-fixture-copy", SourceRoot: source, TargetRoot: target, AdoptionReceipt: recoveredReceipt}
	rebasedSeed, err := config.RelocateProfilePaths(targetSeed, relocation)
	if err != nil {
		t.Fatal(err)
	}
	if targetSeed.LedgerPath != ledgerSource || rebasedSeed.LedgerPath != ledgerTarget ||
		rebasedSeed.CodexHome != externalHome || rebasedSeed.ClaudeCredentialsPath != externalClaude {
		t.Fatalf("seed relocation mutated input or rebased operator paths: original=%+v rebased=%+v", targetSeed, rebasedSeed)
	}
	targetLedger, err := ledger.Open(ctx, ledgerTarget, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = targetLedger.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	options := config.InitialSeedOptions{ProfileRelocation: relocation}
	authority, err := config.OpenAuthorityWithOptions(ctx, targetLedger, targetSeed, options, log)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := authority.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Revision != 2 || snapshot.Config.DataRoot != target || snapshot.Config.LedgerPath != ledgerTarget ||
		snapshot.Config.ShellUDF != filepath.Join(target, "custom", "shell-udf") || snapshot.Config.MemoryDatabaseDirectory != filepath.Join(target, "custom", "memory") {
		t.Fatalf("relocated snapshot revision=%d config paths not rebased: %+v", snapshot.Revision, snapshot.Config)
	}
	if snapshot.Config.CodexHome != externalHome || snapshot.Config.ClaudeCredentialsPath != externalClaude {
		t.Fatalf("external operator paths changed: codex=%q claude=%q", snapshot.Config.CodexHome, snapshot.Config.ClaudeCredentialsPath)
	}
	authority.Close()
	second, err := config.OpenAuthorityWithOptions(ctx, targetLedger, targetSeed, options, log)
	if err != nil {
		t.Fatal(err)
	}
	readback, err := second.Read(ctx)
	if err != nil || readback.Revision != 2 {
		t.Fatalf("reopen revision=%d err=%v", readback.Revision, err)
	}
	tx, err := targetLedger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var actionCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM configuration_actions WHERE source='appdata.relocation'`).Scan(&actionCount); err != nil || actionCount != 1 {
		t.Fatalf("relocation action count=%d err=%v", actionCount, err)
	}
	t.Logf("adopt=%s restart_adopt=%s target_revision=%d relocation_actions=%d source_main_unchanged=true target_only_log_preserved=true conflict_bodies_preserved=true", receipt.Outcome, recoveredReceipt.Outcome, readback.Revision, actionCount)
	tx.Close()
	second.Close()
	if err := targetLedger.Close(); err != nil {
		t.Fatal(err)
	}
	assertUnrelatedLedgerRefused(t, ctx, base, source, target, ledgerSource, targetSeed, options, log)
}

func assertUnrelatedLedgerRefused(t *testing.T, ctx context.Context, base, source, target, sourceLedger string, targetSeed config.Config, options config.InitialSeedOptions, log *slog.Logger) {
	t.Helper()
	foreignPath := filepath.Join(base, "unrelated", "authority.sqlite")
	foreign, err := ledger.Open(ctx, foreignPath, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := foreign.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	foreignIdentity := foreign.Identity()
	if err := foreign.Close(); err != nil {
		t.Fatal(err)
	}
	targetLedgerPath := filepath.Join(target, "custom", "db", "authority.sqlite")
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		_ = os.Remove(targetLedgerPath + suffix)
	}
	foreignBytes, err := os.ReadFile(foreignPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetLedgerPath, foreignBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	retry, err := appdata.Adopt(ctx, appdata.Options{SourceRoot: source, TargetRoot: target, SourceLedgerPath: sourceLedger})
	if err != nil || retry.Outcome != "target_initialized" || retry.RecoveryCause != "ledger_identity_mismatch" {
		t.Fatalf("unrelated target retry=%+v err=%v", retry, err)
	}
	opened, err := ledger.Open(ctx, targetLedgerPath, log)
	if err != nil {
		t.Fatal(err)
	}
	if opened.Identity() != foreignIdentity {
		t.Fatalf("fixture identity=%q want %q", opened.Identity(), foreignIdentity)
	}
	if _, err := config.OpenAuthorityWithOptions(ctx, opened, targetSeed, options, log); err == nil {
		t.Fatal("relocation accepted an unrelated ledger identity")
	}
	opened.Close()
	marker := filepath.Join(target, ".gormlin-adoption-v1.json")
	if err := os.WriteFile(marker, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := hashProfileFile(t, targetLedgerPath)
	if _, err := appdata.Adopt(ctx, appdata.Options{SourceRoot: source, TargetRoot: target, SourceLedgerPath: sourceLedger}); err == nil || !strings.Contains(err.Error(), "lineage provenance is malformed") {
		t.Fatalf("malformed lineage cause=%v", err)
	}
	if after := hashProfileFile(t, targetLedgerPath); after != before {
		t.Fatal("malformed lineage changed the initialized target ledger")
	}
}

func hashProfileFile(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(data)
}

func assertProfileBytes(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("%s = %q, err=%v; want %q", path, data, err, want)
	}
}
