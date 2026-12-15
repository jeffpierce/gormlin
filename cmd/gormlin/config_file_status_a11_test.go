package main

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// An unchanged legacy gormlin.json (no per-key history) is read, its keys
// become the baseline and no key is reported skipped for want of history.
func TestLegacyFileWatchRecordsBaselineWithoutSkips(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	filePath := filepath.Join(root, "gormlin.json")
	if err := os.WriteFile(filePath, []byte(`{"LoggingLevel":"warn"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	input, _, err := config.ReadBootstrapFileReport(root)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	log := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	seed := config.Defaults().WithDataRoot(root)
	seed.BootstrapConfigPath = filepath.Join(root, "seed-without-file.json")
	seed.BootstrapFileDigest = input.Digest
	seed.LoggingLevel = "debug"
	authority, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatalf("open config authority: %v", err)
	}
	defer authority.Close()
	prior := configFileObservations
	configFileObservations = &configFileStatusBoard{}
	t.Cleanup(func() { configFileObservations = prior })
	admin := configFileAdminService(t, configFileObservations)
	stop := startConfigFileWatch(ctx, authority, filePath, log)
	defer stop()
	got := waitForConfigFileStatus(t, func() seam.HostConfigFileDiagnostics { return readConfigFileAdminRow(t, admin) })
	want := "gormlin.json read; no setting changed."
	if got.Message != want {
		t.Fatalf("Admin config-file route message = %q", got.Message)
	}
	if strings.Contains(output.String(), "legacy_file_provenance_unknown") {
		t.Fatalf("watcher still logs the removed legacy skip: %s", output.String())
	}
}

func waitForConfigFileStatus(t *testing.T, current func() seam.HostConfigFileDiagnostics) seam.HostConfigFileDiagnostics {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got := current()
		if got.Message != "" && got.Outcome != seam.ConfigFileNotObserved {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("config-file watcher did not publish an Admin diagnostics row")
	return seam.HostConfigFileDiagnostics{}
}
