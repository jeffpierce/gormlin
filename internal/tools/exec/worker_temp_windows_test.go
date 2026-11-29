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
		rel, err := filepath.Rel(root, work)
		if err != nil || !filepath.IsLocal(rel) || rel == "." {
			t.Fatalf("%s build work folder %q outside %q", tier, work, root)
		}
		t.Logf("%s: WORK=%s", tier, work)
	}
}
