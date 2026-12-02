//go:build windows

package testwsl

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// RequireDefaultDistribution returns the launcher path only when a default
// Linux distribution can run. Unexpected launcher errors fail, not skip.
func RequireDefaultDistribution(t testing.TB) string {
	t.Helper()
	path := filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		t.Skip("wsl.exe not installed")
	} else if err != nil {
		t.Fatalf("stat wsl.exe: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--exec", "true").CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if ctx.Err() == nil && errors.As(err, &exitErr) && noInstalledDistributions(string(out)) {
			t.Skip("wsl.exe installed, but no default WSL distribution is installed")
		}
		t.Fatalf("probe default WSL distribution: %v (output %q)", err, out)
	}
	return path
}
