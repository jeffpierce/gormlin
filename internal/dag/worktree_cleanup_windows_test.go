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

func TestStartupSweepWarnsWhenGitUnregistersLockedResidual(t *testing.T) {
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
	if tries != 1 || strings.Count(f.logText.String(), "level=WARN") != 1 {
		t.Fatalf("tries=%d expected one warning after Git left an unregistered residual: %s", tries, f.logText.String())
	}
	closed = true
	if err := windows.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() {
		t.Fatal("next sweep deleted an unregistered residual")
	}
	if strings.Contains(f.logText.String(), "DAG startup found unregistered worktree residuals") == false {
		t.Fatal("next sweep did not summarize the residual")
	}
	if strings.Count(f.logText.String(), "level=WARN") != 1 {
		t.Fatalf("later startup emitted a second per-path warning: %s", f.logText.String())
	}
	if _, err := os.Stat(f.worktree.Path); err != nil {
		t.Fatalf("residual stat: %v", err)
	}
}
