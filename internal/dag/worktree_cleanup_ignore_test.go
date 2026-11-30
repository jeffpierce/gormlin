package dag

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
)

func TestTopLevelBuildOutputDoesNotRetainOlderTerminalWorktree(t *testing.T) {
	f := newCleanupFixture(t, "ignored-output-run", "failed", "active")
	output := filepath.Join(f.worktree.Path, "out", "gormlin.exe")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		t.Fatal(err)
	}
	cleanupWrite(t, output, "ignored build output")
	count, statusErr := gitworktree.UncommittedPathCount(context.Background(), nil, f.worktree.Path)
	if statusErr != nil || count == 0 {
		t.Fatalf("porcelain status should count the output before cleanup: count=%d err=%v", count, statusErr)
	}
	if status := cleanupCommand(t, f.worktree.Path, "status", "--porcelain", "--untracked-files=all"); status == "" {
		t.Fatal("expected this older checkout's output to appear untracked before explicit exclusion")
	}
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.hasPath() {
		run, err := f.store.copyRun("ignored-output-run")
		if err != nil {
			t.Fatal(err)
		}
		t.Fatalf("terminal worktree with only ignored build output remains: state=%s error=%s logs=%s", run.Tasks[0].Attempts[0].Worktree.State, run.Tasks[0].Attempts[0].Worktree.Error, f.logText.String())
	}
	list := cleanupCommand(t, f.repo, "worktree", "list", "--porcelain")
	if strings.Contains(list, "worktree "+f.worktree.Path+"\n") {
		t.Fatalf("startup sweep left the worktree registered: %s", list)
	}
}
