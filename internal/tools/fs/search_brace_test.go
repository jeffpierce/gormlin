package fs

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/workspace"
	"os"
	"path/filepath"
	"testing"
)

func TestSearchBraceGlob(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.go", "b.ts", "c.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("needle"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := Search(workspace.WithRoot(context.Background(), workspace.Root{Path: dir}), map[string]any{"pattern": "needle", "glob": "*.{go,ts}"})
	if err != nil {
		t.Fatal(err)
	}
	if got := resultMap(t, result.Content)["count"]; got != float64(2) {
		t.Fatalf("count=%v", got)
	}
}
