package computeruse

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
)

func TestWorkerDiagnosticCaptureFollowsLiveComputerModuleSelection(t *testing.T) {
	handler := diag.New()
	log := slog.New(handler)
	ctx := context.Background()
	backend := &workerBackend{dataRoot: t.TempDir(), log: log}
	// diag.Handler.Enabled intentionally defers filtering until Handle. It
	// cannot decide whether retaining a private payload is authorized.
	if !log.Enabled(ctx, slog.LevelDebug) {
		t.Fatal("fixture no longer exercises deferred module filtering")
	}
	handler.SetModules([]string{"bridge"})
	if message := backend.debugDiagnostic(ctx, []byte("private native stack")); message != "" {
		t.Fatalf("unselected computer diagnostics captured: %q", message)
	}
	directory := filepath.Join(backend.dataRoot, "computer-use", "diagnostics")
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatalf("unselected diagnostic directory exists: %v", err)
	}
	handler.SetModules([]string{"computer"})
	if message := backend.debugDiagnostic(ctx, []byte("private native stack")); !strings.Contains(message, directory) {
		t.Fatalf("selected module did not return its private diagnostic path: %q", message)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 {
		t.Fatalf("selected diagnostic files: %v, %v", entries, err)
	}
	handler.SetModules(nil)
	if message := backend.debugDiagnostic(ctx, []byte("second private stack")); message != "" {
		t.Fatalf("live disable did not stop diagnostic capture: %q", message)
	}
}
