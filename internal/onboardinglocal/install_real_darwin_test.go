//go:build darwin

package onboardinglocal

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Scratch proof only: the real download, disk image, copy, start and model pull on a hosted Mac without Ollama.
func TestRealOllamaInstall(t *testing.T) {
	if os.Getenv("GORMLIN_REAL_OLLAMA_INSTALL") != "1" {
		t.Skip("installs Ollama for real")
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	manager := newManager(context.Background(), nil, log, nil, nil)
	consent := seam.LocalModelSetupConsent{Action: "install", ConfigRevision: 7, Endpoint: "http://127.0.0.1:11434", Model: "qwen3-embedding:0.6b"}
	manager.SetEmbeddingSetupConfig(func(context.Context) (uint64, string, string, error) {
		return 7, consent.Endpoint, consent.Model, nil
	})
	bindSetupJobs(t, manager)
	t.Cleanup(manager.Close)
	if _, err := startSetup(manager, "real", consent); err != nil {
		t.Fatal(err)
	}
	op := setupOperation(manager, "real")
	select {
	case <-op.done:
	case <-time.After(4 * time.Minute):
		t.Fatal("the setup did not end within 4 minutes")
	}
	manager.mu.Lock()
	view := op.view
	manager.mu.Unlock()
	t.Logf("ended: %+v", view)
	if view.Status != "succeeded" {
		t.Fatalf("Ollama setup ended %s at %s: %s", view.Status, view.Stage, view.Cause)
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "gormlin-ollama-*")); len(left) != 0 {
		t.Errorf("the installer left its download folder behind: %v", left)
	}
}
