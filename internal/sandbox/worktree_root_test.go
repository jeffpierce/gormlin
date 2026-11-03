package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
)

// A DAG worker's workspace is its worktree, which lives beside the data root:
// it is a valid writable root while the data root stays protected. A
// worktree inside the data root (the old location, witnessed 2026-11-03) is
// refused, because the child would then reach the data root.
func TestDAGWorktreeRootIsOutsideTheProtectedDataRoot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataRoot := filepath.Join(base, "Gormlin")
	root, err := gitworktree.RootFor(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	if root != filepath.Join(base, "Gormlin-worktrees") {
		t.Fatalf("worktree root = %q", root)
	}
	worktree := filepath.Join(root, "run1", "alpha-3725f073-a1")
	inside := filepath.Join(dataRoot, "worktrees", "run1", "alpha-3725f073-a1")
	for _, dir := range []string{worktree, inside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	masked := (&Confiner{DataRoot: dataRoot}).maskedRoots()
	if !slices.Contains(masked, dataRoot) || slices.Contains(masked, root) {
		t.Fatalf("protected roots = %q", masked)
	}
	if err := (launchSpec{workspace: worktree, masked: masked}).outsideMasked(); err != nil {
		t.Fatalf("worktree beside the data root refused: %v", err)
	}
	if err := (launchSpec{workspace: inside, masked: masked}).outsideMasked(); err == nil {
		t.Fatal("worktree inside the data root was accepted")
	}
}
