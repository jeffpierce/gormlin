package main

import (
	"bytes"
	"context"
	"errors"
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

func TestAppliedConfigFileAdminMessageOmitsRevisionAndConsumerAcknowledgement(t *testing.T) {
	revision := uint64(42)
	status := appliedStatus(configFileStatus{FileDigest: "digest"}, config.FileApplyPreview{Changed: []string{"debug_modules"}}, nil, &revision)
	board := &configFileStatusBoard{}
	board.Publish(status)
	got := readConfigFileAdminRow(t, configFileAdminService(t, board))
	if got.Message != "gormlin.json applied: debug_modules." || strings.Contains(got.Message, "revision") || strings.Contains(got.Message, "consumer") {
		t.Fatalf("Admin diagnostic message = %q", got.Message)
	}
	if status.Revision == nil || *status.Revision != revision {
		t.Fatalf("log/diagnostic revision was not retained: %+v", status.Revision)
	}
}

func TestConfigFileWatchKeepsConsumerFailureInLogOnly(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	filePath := filepath.Join(root, "gormlin.json")
	var output bytes.Buffer
	log := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	seed := config.Defaults().WithDataRoot(root)
	seed.BootstrapConfigPath = filepath.Join(root, "seed-without-file.json")
	authority, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatalf("open config authority: %v", err)
	}
	defer authority.Close()
	initial, err := authority.Read(ctx)
	if err != nil {
		t.Fatalf("read initial config: %v", err)
	}
	desiredLevel := "warn"
	if initial.Config.LoggingLevel == desiredLevel {
		desiredLevel = "info"
	}
	if err := os.WriteFile(filePath, []byte(`{"LoggingLevel":"`+desiredLevel+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	unsubscribe := authority.SubscribeConsumer("test-consumer", func(snapshot config.Snapshot) error {
		if snapshot.Config.LoggingLevel == desiredLevel {
			return errors.New("consumer unavailable")
		}
		return nil
	})
	defer unsubscribe()
	prior := configFileObservations
	board := &configFileStatusBoard{}
	applied := make(chan seam.HostConfigFileDiagnostics, 1)
	admin := configFileAdminService(t, board)
	board.publish = func(status configFileStatus) {
		if status.Outcome == configFileApplied || status.Outcome == configFilePartiallyApplied {
			if row, err := configFileAdminRow(admin); err == nil {
				applied <- row
			}
		}
	}
	configFileObservations = board
	t.Cleanup(func() { configFileObservations = prior })
	stop := startConfigFileWatch(ctx, authority, filePath, log)
	defer stop()
	got := waitForPublishedConfigFileStatus(t, applied)
	if got.Outcome != seam.ConfigFileApplied {
		t.Fatalf("watcher did not apply the file before observing its consumer failure: outcome=%q message=%q initial_level=%q desired_level=%q log=%s",
			got.Outcome, got.Message, initial.Config.LoggingLevel, desiredLevel, output.String())
	}
	if strings.Contains(got.Message, "consumer") || strings.Contains(got.Message, "revision") {
		t.Fatalf("operator-facing config-file message contains the consumer acknowledgement: %q", got.Message)
	}
	if !strings.Contains(output.String(), "configuration file saved but an active consumer did not apply the new effect") || !strings.Contains(output.String(), "cause=consumer_effect_failed") {
		t.Fatalf("consumer failure WARN receipt is missing: %s", output.String())
	}
}

func waitForPublishedConfigFileStatus(t *testing.T, statuses <-chan seam.HostConfigFileDiagnostics) seam.HostConfigFileDiagnostics {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case got := <-statuses:
			return got
		case <-timer.C:
			t.Fatal("config-file watcher did not publish an applied Admin diagnostics row")
			return seam.HostConfigFileDiagnostics{}
		}
	}
}
