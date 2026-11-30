package dag

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIgnoredBuildOutputDoesNotRetainTerminalWorktree(t *testing.T) {
	f := newCleanupFixture(t, "ignored-output-run", "failed", "active")
	cleanupWrite(t, filepath.Join(f.worktree.Path, ".gitignore"), "/out/\n")
	cleanupGit(t, f.worktree.Path, "add", "--", ".gitignore")
	cleanupGit(t, f.worktree.Path, "-c", "user.name=worker", "-c", "user.email=worker@example.invalid", "commit", "--quiet", "-m", "ignore build output")
	output := filepath.Join(f.worktree.Path, "out", "gormlin.exe")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		t.Fatal(err)
	}
	cleanupWrite(t, output, "ignored build output")
	if ignored := cleanupCommand(t, f.worktree.Path, "check-ignore", "-v", "out/gormlin.exe"); !strings.Contains(ignored, "/out/") {
		t.Fatalf("Git did not apply the build-output ignore rule: %s", ignored)
	}
	if status := cleanupCommand(t, f.worktree.Path, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("ignored build output appears as uncommitted: %q", status)
	}
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.hasPath() {
		t.Fatal("terminal worktree with only ignored build output remains")
	}
	list := cleanupCommand(t, f.repo, "worktree", "list", "--porcelain")
	if strings.Contains(list, "worktree "+f.worktree.Path+"\n") {
		t.Fatalf("startup sweep left the worktree registered: %s", list)
	}
}
