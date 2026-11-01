package providerhost

// What these checks protect, from the 2026-09-21 ruling in
// contracts/catalog/provider-native-enrollment.v1.md: a wrapper is never the
// pinned value, a path an operator pointed at is validated exactly like a
// searched one, and a resolved path that differs from an already prepared
// executable is still an explicit qualification hold rather than a silent swap
// beneath active operations. The Codex install is built here on disk, so the
// search runs against real files rather than a stubbed filesystem.

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCodexAppBundleExecutableUsesContentsResources(t *testing.T) {
	app := filepath.Join(t.TempDir(), "Codex.app")
	executable := filepath.Join(app, "Contents", "Resources", "codex")
	if err := os.MkdirAll(filepath.Dir(executable), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable, []byte("fixture"), 0o755); err != nil {
		t.Fatal(err)
	}
	resolved, ok := codexAppBundleExecutable(app)
	if !ok || resolved != executable {
		t.Fatalf("bundle resolved to %q (ok=%v), want %q", resolved, ok, executable)
	}
	if _, ok := codexAppBundleExecutable(filepath.Dir(app)); ok {
		t.Fatal("a non-app directory was treated as a Codex bundle")
	}
}
