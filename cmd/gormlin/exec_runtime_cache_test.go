package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

func TestExecRuntimeCacheReusesDiscoveryUntilOverridesChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bash")
	cache := newExecRuntimeCache(nil, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	first, err := cache.ensure(context.Background(), config.Snapshot{Revision: 1, Config: config.Config{Tools: config.ToolsConfig{ExecRuntimes: map[string]string{"bash": path}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.table.Get(toolsexec.Bash); err == nil {
		t.Fatal("missing configured path unexpectedly resolved")
	}
	if err := os.WriteFile(path, []byte("shell"), 0o600); err != nil {
		t.Fatal(err)
	}
	unchanged, err := cache.ensure(context.Background(), config.Snapshot{Revision: 2, Config: config.Config{Tools: config.ToolsConfig{ExecRuntimes: map[string]string{"bash": path}}}})
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.state.ConfigRevision != 2 || unchanged.discoveryRevision != 1 || !unchanged.state.ObservedAt.Equal(first.state.ObservedAt) {
		t.Fatalf("revision 2 lost discovery provenance: %#v", unchanged.state)
	}
	if _, err := unchanged.table.Get(toolsexec.Bash); err == nil {
		t.Fatal("unchanged override was unexpectedly probed again")
	}
	if _, err := cache.ensure(context.Background(), config.Snapshot{Revision: 3, Config: config.Config{Tools: config.ToolsConfig{ExecRuntimes: map[string]string{}}}}); err != nil {
		t.Fatal(err)
	}
	restored, err := cache.ensure(context.Background(), config.Snapshot{Revision: 4, Config: config.Config{Tools: config.ToolsConfig{ExecRuntimes: map[string]string{"bash": path}}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := restored.table.Get(toolsexec.Bash); err != nil || got.Path != path {
		t.Fatalf("restored path = %#v, err %v; want freshly resolved %q", got, err, path)
	}
}
