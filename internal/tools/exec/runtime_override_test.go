package exec

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInvalidConfiguredRuntimeRemainsAnObservedUnresolvedRuntime(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-shell")
	table, err := ResolveAll(Config{Overrides: map[ID]string{Bash: missing}}, nil)
	if err != nil {
		t.Fatalf("invalid runtime path rejected the table: %v", err)
	}
	_, err = table.Get(Bash)
	if err == nil || !strings.Contains(err.Error(), "tools.exec_runtimes.bash") || !strings.Contains(err.Error(), "unresolved") {
		t.Fatalf("configured Bash result = %v, want unresolved error naming its setting", err)
	}
	observations := table.Observations()
	if runtime.GOOS != "windows" {
		if len(observations) != 1 || observations[0].RuntimeID != "bash" || observations[0].State != "unresolved" {
			t.Fatalf("runtime observations = %#v, want only the posix-sh runtime, unresolved", observations)
		}
		return
	}
	if len(observations) != 4 || observations[0].RuntimeID != "pwsh" || observations[1].RuntimeID != "cmd" || observations[2].RuntimeID != "bash" || observations[3].RuntimeID != "wsl" {
		t.Fatalf("runtime observations = %#v, want all four named runtime states", observations)
	}
}
