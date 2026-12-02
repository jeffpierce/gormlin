//go:build windows

package dag

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"golang.org/x/sys/windows"
)

func TestStartupSweepFinishesHalfTreeGitLeftAfterLockedFile(t *testing.T) {
	f := newCleanupFixture(t, "locked-file-run", "failed", "active")
	locked := filepath.Join(f.worktree.Path, "locked.txt")
	cleanupWrite(t, locked, "held open")
	cleanupGit(t, f.worktree.Path, "add", "--", "locked.txt")
	cleanupGit(t, f.worktree.Path, "-c", "user.name=worker", "-c", "user.email=worker@example.invalid", "commit", "--quiet", "-m", "lock target")
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(locked), windows.GENERIC_READ, windows.FILE_SHARE_READ,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = windows.CloseHandle(h)
		}
	}()
	tries := 0
	f.store.removeWorktree = func(ctx context.Context, logger *slog.Logger, repo, path string) error {
		tries++
		return gitworktree.Remove(ctx, logger, repo, path)
	}
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() {
		t.Fatal("locked worktree was removed")
	}
	if _, registered, err := gitworktree.RegistrationAt(context.Background(), nil, f.repo, f.worktree.Path); err != nil || registered {
		t.Fatalf("expected Git to drop the registration after its failed removal: registered=%v err=%v", registered, err)
	}
	// Prime ruling 2026-12-01: never a silent half-tree. The first pass keeps it
	// as cleanup_pending with the real cause (ERROR once); once the file is
	// closed the next pass finishes the delete of the checkout git had found clean.
	if tries != 1 || strings.Count(f.logText.String(), "level=ERROR") != 1 || strings.Contains(f.logText.String(), "level=WARN") {
		t.Fatalf("tries=%d expected one ERROR after Git left an unregistered half-tree: %s", tries, f.logText.String())
	}
	run, err := f.store.copyRun("locked-file-run")
	if wt := run.Tasks[0].Attempts[0].Worktree; err != nil || wt.State != "cleanup_pending" || !strings.Contains(wt.Error, "being used by another process") {
		t.Fatalf("half-tree not recorded with its cause: %+v err=%v", wt, err)
	}
	closed = true
	if err := windows.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.hasPath() {
		t.Fatal("next sweep left the half-tree")
	}
	if strings.Count(f.logText.String(), "level=ERROR") != 1 {
		t.Fatalf("later sweep repeated the ERROR: %s", f.logText.String())
	}
	if _, err := os.Stat(f.worktree.Path); !os.IsNotExist(err) {
		t.Fatalf("residual stat: %v", err)
	}
}
