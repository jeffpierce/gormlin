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
)

func TestPreviewReadFailureStatusShowsItsCauseOnAdminDiagnostics(t *testing.T) {
	board := &configFileStatusBoard{}
	board.Publish(previewReadFailureStatus("digest", "snapshot_invalid"))
	got := readConfigFileAdminRow(t, configFileAdminService(t, board))
	if got.Message != "Could not read current settings for gormlin.json (snapshot_invalid)." || strings.Contains(got.Message, "changed while") {
		t.Fatalf("Admin diagnostic message = %q", got.Message)
	}
}

func TestConfigFileWatchDoesNotReportARevisionMoveAsAReadFailure(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	filePath := filepath.Join(root, "gormlin.json")
	if err := os.WriteFile(filePath, []byte(`{"LoggingLevel":"warn"}`), 0o600); err != nil {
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
	seed.LoggingLevel = "debug"
	authority, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, log)
	if err != nil {
		t.Fatalf("open config authority: %v", err)
	}
	defer authority.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	released := false
	releaseConsumer := func() {
		if !released {
			close(release)
			released = true
		}
	}
	defer releaseConsumer()
	blocked := false
	unsubscribe := authority.SubscribeConsumer("revision-race", func(config.Snapshot) error {
		if !blocked {
			blocked = true
			close(entered)
			<-release
		}
		return nil
	})
	defer unsubscribe()

	prior := configFileObservations
	board := &configFileStatusBoard{}
	published := make(chan configFileStatus, 8)
	board.publish = func(status configFileStatus) { published <- status }
	configFileObservations = board
	t.Cleanup(func() { configFileObservations = prior })
	admin := configFileAdminService(t, board)
	stop := startConfigFileWatch(ctx, authority, filePath, log)
	defer stop()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("watcher did not enter the settings consumer before preview")
	}

	changed := make(chan error, 1)
	go func() {
		_, applyErr := authority.ApplyDebugModules([]string{"bridge"})
		changed <- applyErr
	}()
	deadline := time.Now().Add(5 * time.Second)
	for authority.Current().Revision <= 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if authority.Current().Revision <= 1 {
		t.Fatal("concurrent settings change did not advance the live revision")
	}
	releaseConsumer()
	select {
	case err := <-changed:
		if err != nil {
			t.Fatalf("apply concurrent settings change: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent settings change did not finish")
	}

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case status := <-published:
			row := readConfigFileAdminRow(t, admin)
			if strings.Contains(status.Message, "Settings changed while Gormlin was preparing") || strings.Contains(row.Message, "Settings changed while Gormlin was preparing") {
				t.Fatalf("Admin route described the revision move as a settings change: %q", row.Message)
			}
			if status.Outcome == configFileApplied {
				return
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Fatalf("watcher did not publish an applied Admin row: %s", output.String())
}
