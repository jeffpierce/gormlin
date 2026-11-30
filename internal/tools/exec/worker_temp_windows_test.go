package exec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWindowsWorkerGoBuildScratch(t *testing.T) {
	w := newWinWorld(t)
	root := filepath.Join(t.TempDir(), "worker scratch")
	t.Setenv("GORMLIN_WORKER_TEMP", root)
	source := filepath.Join(w.ws, "main.go")
	if err := os.WriteFile(source, []byte("package main\nfunc main() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tier := range []seam.PermissionTier{seam.PermissionTierFull, seam.PermissionTierProject} {
		output, code := w.launch(t, tier, "go", "build", "-work", "-o", filepath.Join(w.ws, "probe.exe"), source)
		if code != 0 {
			t.Fatalf("%s build failed: %s", tier, output)
		}
		var work string
		for _, line := range strings.Split(output, "\n") {
			if path, ok := strings.CutPrefix(strings.TrimSpace(line), "WORK="); ok {
				work = path
			}
		}
		// Compare long-form paths: a runner's TEMP can be an 8.3 short name
		// (RUNNER~1) while go reports the long one (runneradmin), or the reverse.
		rel, err := filepath.Rel(longPath(t, root), longPath(t, work))
		if err != nil || !filepath.IsLocal(rel) || rel == "." {
			t.Fatalf("%s build work folder %q outside %q", tier, work, root)
		}
		t.Logf("%s: WORK=%s", tier, work)
	}
}

// longPath resolves path to its long, final form so 8.3 short names and long
// names of the same folder compare equal. The project tier's sandbox folder is
// gone once the command ends, so it resolves the deepest folder that still
// exists and keeps the rest of the path as reported.
func longPath(t *testing.T, path string) string {
	t.Helper()
	for dir := path; ; {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			rest, err := filepath.Rel(dir, path)
			if err != nil {
				t.Fatalf("relate %q to %q: %v", path, dir, err)
			}
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no existing folder above %q", path)
		}
		dir = parent
	}
}
