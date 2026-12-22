//go:build !windows

package exec

import (
	"os/exec"
	"runtime"
	"testing"
)

func projectSandboxKeys(t *testing.T) []string {
	t.Helper()
	if runtime.GOOS == "linux" {
		if _, err := exec.LookPath("bwrap"); err != nil {
			t.Skip("requires bubblewrap")
		}
	}
	return nil
}
