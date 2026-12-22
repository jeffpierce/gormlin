package pathid_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// caseSensitiveDir returns an empty folder in which "Notes" and "notes" are
// two names. On Windows it turns on per-folder case sensitivity (NTFS) with
// fsutil and skips if that is not available; on a volume that ignores case
// elsewhere it skips.
func caseSensitiveDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "cs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("fsutil.exe", "file", "setCaseSensitiveInfo", dir, "enable").CombinedOutput(); err != nil {
			t.Skipf("cannot make a case-sensitive folder here: %v %s", err, out)
		}
	}
	probe := filepath.Join(dir, "Probe")
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(probe)
	if _, err := os.Stat(filepath.Join(dir, "probe")); err == nil {
		t.Skip("this folder ignores case")
	}
	return dir
}
