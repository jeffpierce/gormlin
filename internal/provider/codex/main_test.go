package codex

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain leaves only git and the system's own programs on PATH. A Project
// policy looks through the whole folder of every program on PATH for other
// names of protected files, and on a CI runner with a cold disk that passed the
// one-minute limit. The tests against a real Codex keep the PATH they are given.
func TestMain(m *testing.M) {
	witness := false
	for _, entry := range os.Environ() {
		witness = witness || strings.HasPrefix(entry, "GORMLIN_WITNESS_CODEX")
	}
	if git, err := exec.LookPath("git"); err == nil && !witness {
		folders := []string{filepath.Dir(git)}
		if root := os.Getenv("SystemRoot"); root != "" {
			folders = append(folders, filepath.Join(root, "System32"))
		} else {
			folders = append(folders, "/usr/bin", "/bin")
		}
		if err := os.Setenv("PATH", strings.Join(folders, string(os.PathListSeparator))); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}
